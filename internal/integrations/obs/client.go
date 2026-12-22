package obs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

const (
	opHello           = 0
	opIdentify        = 1
	opIdentified      = 2
	opEvent           = 5
	opRequest         = 6
	opRequestResponse = 7

	defaultPingInterval   = 15 * time.Second
	defaultPongTimeout    = 10 * time.Second
	defaultRequestTimeout = 3 * time.Second
	defaultMaxMessageSize = 1 << 20 // 1 MiB
)

// IdleReadDeadline returns pingInterval + pongTimeout per Cyberdeck's WebSocket keepalive invariant.
func IdleReadDeadline(pingInterval, pongTimeout time.Duration) time.Duration {
	if pingInterval <= 0 {
		pingInterval = defaultPingInterval
	}
	if pongTimeout <= 0 {
		pongTimeout = defaultPongTimeout
	}
	return pingInterval + pongTimeout
}

// Event represents an incoming OBS WebSocket v5 event.
type Event struct {
	Type string          `json:"eventType"`
	Data json.RawMessage `json:"eventData,omitempty"`
}

// StateSnapshot captures a thread-safe snapshot of OBS connection and studio state.
type StateSnapshot struct {
	Connected    bool            `json:"connected"`
	URL          string          `json:"url,omitempty"`
	CurrentScene string          `json:"currentScene,omitempty"`
	Scenes       []string        `json:"scenes,omitempty"`
	Streaming    bool            `json:"streaming"`
	Recording    bool            `json:"recording"`
	MutedInputs  map[string]bool `json:"mutedInputs,omitempty"`
	LastError    string          `json:"lastError,omitempty"`
	UpdatedAt    time.Time       `json:"updatedAt,omitempty"`
}

// ClientConfig configures the OBS WebSocket v5 client.
type ClientConfig struct {
	URL            string
	Password       string
	PingInterval   time.Duration
	PongTimeout    time.Duration
	RequestTimeout time.Duration
	OnEvent        func(ev Event, snap StateSnapshot)
}

type wsEnvelope struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d"`
}

type helloPayload struct {
	OBSWebSocketVersion string `json:"obsWebSocketVersion"`
	RPCVersion          int    `json:"rpcVersion"`
	Authentication      *struct {
		Challenge string `json:"challenge"`
		Salt      string `json:"salt"`
	} `json:"authentication,omitempty"`
}

type identifyPayload struct {
	RPCVersion         int    `json:"rpcVersion"`
	Authentication     string `json:"authentication,omitempty"`
	EventSubscriptions int    `json:"eventSubscriptions"`
}

type requestPayload struct {
	RequestType string `json:"requestType"`
	RequestID   string `json:"requestId"`
	RequestData any    `json:"requestData,omitempty"`
}

type requestResponsePayload struct {
	RequestType   string `json:"requestType"`
	RequestID     string `json:"requestId"`
	RequestStatus struct {
		Result  bool   `json:"result"`
		Code    int    `json:"code"`
		Comment string `json:"comment,omitempty"`
	} `json:"requestStatus"`
	ResponseData json.RawMessage `json:"responseData,omitempty"`
}

type eventPayload struct {
	EventType string          `json:"eventType"`
	EventData json.RawMessage `json:"eventData,omitempty"`
}

type reqResult struct {
	resp requestResponsePayload
	err  error
}

// Client is a pure-Go OBS WebSocket v5 client using github.com/coder/websocket exclusively.
type Client struct {
	cfg            ClientConfig
	pingInterval   time.Duration
	pongTimeout    time.Duration
	requestTimeout time.Duration

	connectMu sync.Mutex
	mu        sync.Mutex
	conn      *websocket.Conn
	connCtx   context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	writeMu   sync.Mutex

	pending map[string]chan reqResult
	state   StateSnapshot
}

// NewClient creates an OBS WebSocket v5 client with the given configuration.
func NewClient(cfg ClientConfig) *Client {
	pingInt := cfg.PingInterval
	if pingInt <= 0 {
		pingInt = defaultPingInterval
	}
	pongTO := cfg.PongTimeout
	if pongTO <= 0 {
		pongTO = defaultPongTimeout
	}
	reqTO := cfg.RequestTimeout
	if reqTO <= 0 {
		reqTO = defaultRequestTimeout
	}
	return &Client{
		cfg:            cfg,
		pingInterval:   pingInt,
		pongTimeout:    pongTO,
		requestTimeout: reqTO,
		pending:        make(map[string]chan reqResult),
		state: StateSnapshot{
			URL:         cfg.URL,
			MutedInputs: make(map[string]bool),
		},
	}
}

// Connect dials the OBS WebSocket v5 endpoint, completes Hello/Identify authentication,
// and starts the keepalive ping and reader loops.
func (c *Client) Connect(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	c.connectMu.Lock()
	defer c.connectMu.Unlock()

	if err := domain.ValidateOBSURL(c.cfg.URL); err != nil {
		c.setError(err.Error())
		return err
	}

	c.Close()

	dialCtx, dialCancel := context.WithTimeout(ctx, 5*time.Second)
	defer dialCancel()

	conn, _, err := websocket.Dial(dialCtx, c.cfg.URL, nil)
	if err != nil {
		c.setError(err.Error())
		return fmt.Errorf("obs websocket dial: %w", err)
	}
	conn.SetReadLimit(defaultMaxMessageSize)

	if err := c.handshake(dialCtx, conn); err != nil {
		_ = conn.Close(websocket.StatusNormalClosure, "handshake failed")
		c.setError(err.Error())
		return err
	}

	connCtx, cancel := context.WithCancel(context.Background())
	lastActivity := &atomic.Int64{}
	lastActivity.Store(time.Now().UnixNano())

	c.mu.Lock()
	c.conn = conn
	c.connCtx = connCtx
	c.cancel = cancel
	c.state.Connected = true
	c.state.URL = c.cfg.URL
	c.state.LastError = ""
	c.state.UpdatedAt = time.Now().UTC()
	c.wg.Add(2)
	c.mu.Unlock()

	go c.readLoop(conn, connCtx, lastActivity)
	go c.pingLoop(conn, connCtx, lastActivity)
	return nil
}

func (c *Client) handshake(ctx context.Context, conn *websocket.Conn) error {
	env, err := readEnvelope(ctx, conn)
	if err != nil {
		return fmt.Errorf("obs read hello: %w", err)
	}
	if env.Op != opHello {
		return fmt.Errorf("obs expected Hello (op 0), got op %d", env.Op)
	}
	var hello helloPayload
	if err := json.Unmarshal(env.D, &hello); err != nil {
		return fmt.Errorf("obs decode hello: %w", err)
	}

	ident := identifyPayload{
		RPCVersion:         1,
		EventSubscriptions: 0xFFFF,
	}
	if hello.Authentication != nil && hello.Authentication.Challenge != "" {
		ident.Authentication = computeOBSAuth(c.cfg.Password, hello.Authentication.Salt, hello.Authentication.Challenge)
	}
	if err := writeEnvelope(ctx, conn, opIdentify, ident); err != nil {
		return fmt.Errorf("obs send identify: %w", err)
	}

	replyEnv, err := readEnvelope(ctx, conn)
	if err != nil {
		return fmt.Errorf("obs read identified: %w", err)
	}
	if replyEnv.Op != opIdentified {
		return fmt.Errorf("obs expected Identified (op 2), got op %d", replyEnv.Op)
	}
	return nil
}

// computeOBSAuth computes the OBS WebSocket v5 SHA-256 challenge-response authentication string:
// base64(sha256(base64(sha256(password + salt)) + challenge)).
func computeOBSAuth(password, salt, challenge string) string {
	secretHash := sha256.Sum256([]byte(password + salt))
	secret := base64.StdEncoding.EncodeToString(secretHash[:])
	authHash := sha256.Sum256([]byte(secret + challenge))
	return base64.StdEncoding.EncodeToString(authHash[:])
}

// State returns a snapshot of the current OBS state.
func (c *Client) State() StateSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cloneStateLocked()
}

func (c *Client) cloneStateLocked() StateSnapshot {
	out := c.state
	out.Scenes = append([]string(nil), c.state.Scenes...)
	if c.state.MutedInputs != nil {
		out.MutedInputs = make(map[string]bool, len(c.state.MutedInputs))
		for k, v := range c.state.MutedInputs {
			out.MutedInputs[k] = v
		}
	}
	return out
}

// SwitchScene switches the active OBS program scene.
func (c *Client) SwitchScene(ctx context.Context, sceneName string) error {
	if strings.TrimSpace(sceneName) == "" {
		return errors.New("obs sceneName is required")
	}
	_, err := c.call(ctx, "SetCurrentProgramScene", map[string]any{"sceneName": sceneName})
	if err == nil {
		c.mu.Lock()
		c.state.CurrentScene = sceneName
		c.state.UpdatedAt = time.Now().UTC()
		c.mu.Unlock()
	}
	return err
}

// ToggleStream toggles OBS output streaming.
func (c *Client) ToggleStream(ctx context.Context) error {
	resp, err := c.call(ctx, "ToggleStream", nil)
	if err != nil {
		return err
	}
	var data struct {
		OutputActive *bool `json:"outputActive"`
	}
	if len(resp.ResponseData) > 0 && json.Unmarshal(resp.ResponseData, &data) == nil && data.OutputActive != nil {
		c.mu.Lock()
		c.state.Streaming = *data.OutputActive
		c.state.UpdatedAt = time.Now().UTC()
		c.mu.Unlock()
	}
	return nil
}

// ToggleRecord toggles OBS output recording.
func (c *Client) ToggleRecord(ctx context.Context) error {
	resp, err := c.call(ctx, "ToggleRecord", nil)
	if err != nil {
		return err
	}
	var data struct {
		OutputActive *bool `json:"outputActive"`
	}
	if len(resp.ResponseData) > 0 && json.Unmarshal(resp.ResponseData, &data) == nil && data.OutputActive != nil {
		c.mu.Lock()
		c.state.Recording = *data.OutputActive
		c.state.UpdatedAt = time.Now().UTC()
		c.mu.Unlock()
	}
	return nil
}

// SaveReplayBuffer triggers OBS replay buffer save.
func (c *Client) SaveReplayBuffer(ctx context.Context) error {
	_, err := c.call(ctx, "SaveReplayBuffer", nil)
	return err
}

// SetInputMute sets mute state on an OBS audio input source.
func (c *Client) SetInputMute(ctx context.Context, inputName string, muted bool) error {
	if strings.TrimSpace(inputName) == "" {
		return errors.New("obs inputName is required")
	}
	_, err := c.call(ctx, "SetInputMute", map[string]any{
		"inputName":  inputName,
		"inputMuted": muted,
	})
	if err == nil {
		c.mu.Lock()
		if c.state.MutedInputs == nil {
			c.state.MutedInputs = make(map[string]bool)
		}
		c.state.MutedInputs[inputName] = muted
		c.state.UpdatedAt = time.Now().UTC()
		c.mu.Unlock()
	}
	return err
}

// Close closes the WebSocket connection and waits for background reader and keepalive loops to exit.
func (c *Client) Close() error {
	c.mu.Lock()
	conn := c.conn
	cancel := c.cancel
	c.conn = nil
	c.cancel = nil
	c.connCtx = nil
	c.state.Connected = false
	c.failAllPendingLocked(errors.New("obs client closed"))
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	var err error
	if conn != nil {
		err = conn.Close(websocket.StatusNormalClosure, "closing")
	}
	c.wg.Wait()
	return err
}

func (c *Client) call(ctx context.Context, reqType string, reqData any) (requestResponsePayload, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	reqID, err := newRequestID()
	if err != nil {
		return requestResponsePayload{}, err
	}

	c.mu.Lock()
	conn := c.conn
	if conn == nil {
		c.mu.Unlock()
		return requestResponsePayload{}, errors.New("obs not connected")
	}
	ch := make(chan reqResult, 1)
	c.pending[reqID] = ch
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, reqID)
		c.mu.Unlock()
	}()

	callCtx, cancel := context.WithTimeout(ctx, c.requestTimeout)
	defer cancel()

	payload := requestPayload{
		RequestType: reqType,
		RequestID:   reqID,
		RequestData: reqData,
	}

	c.writeMu.Lock()
	writeErr := writeEnvelope(callCtx, conn, opRequest, payload)
	c.writeMu.Unlock()
	if writeErr != nil {
		return requestResponsePayload{}, writeErr
	}

	select {
	case res := <-ch:
		if res.err != nil {
			return requestResponsePayload{}, res.err
		}
		if !res.resp.RequestStatus.Result {
			return res.resp, fmt.Errorf("obs %s failed (code %d): %s", reqType, res.resp.RequestStatus.Code, res.resp.RequestStatus.Comment)
		}
		return res.resp, nil
	case <-callCtx.Done():
		return requestResponsePayload{}, callCtx.Err()
	}
}

func (c *Client) readLoop(conn *websocket.Conn, connCtx context.Context, lastActivity *atomic.Int64) {
	defer c.wg.Done()

	for {
		if connCtx.Err() != nil {
			return
		}
		env, err := readEnvelope(connCtx, conn)
		if err != nil {
			c.handleDisconnect(conn, err)
			return
		}
		lastActivity.Store(time.Now().UnixNano())

		switch env.Op {
		case opRequestResponse:
			var resp requestResponsePayload
			if err := json.Unmarshal(env.D, &resp); err != nil {
				slog.Default().Warn("obs malformed requestResponse payload", "error", err)
				c.setError("malformed requestResponse payload")
				continue
			}
			if resp.RequestID != "" {
				c.mu.Lock()
				ch, ok := c.pending[resp.RequestID]
				if ok {
					delete(c.pending, resp.RequestID)
				}
				c.mu.Unlock()
				if ok {
					ch <- reqResult{resp: resp}
				}
			}
		case opEvent:
			var ev eventPayload
			if err := json.Unmarshal(env.D, &ev); err != nil {
				slog.Default().Warn("obs malformed event payload", "error", err)
				c.setError("malformed event payload")
				continue
			}
			c.handleEvent(ev)
		}
	}
}

func (c *Client) pingLoop(conn *websocket.Conn, connCtx context.Context, lastActivity *atomic.Int64) {
	defer c.wg.Done()
	idle := IdleReadDeadline(c.pingInterval, c.pongTimeout)
	ticker := time.NewTicker(c.pingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-connCtx.Done():
			return
		case <-ticker.C:
			if time.Since(time.Unix(0, lastActivity.Load())) > idle {
				c.handleDisconnect(conn, fmt.Errorf("obs keepalive idle deadline exceeded (%s)", idle))
				return
			}
			pingCtx, cancel := context.WithTimeout(connCtx, c.pongTimeout)
			err := conn.Ping(pingCtx)
			cancel()
			if err != nil {
				c.handleDisconnect(conn, fmt.Errorf("obs keepalive ping: %w", err))
				return
			}
			lastActivity.Store(time.Now().UnixNano())
		}
	}
}

func (c *Client) handleEvent(ev eventPayload) {
	c.mu.Lock()
	switch ev.EventType {
	case "CurrentProgramSceneChanged":
		var d struct {
			SceneName string `json:"sceneName"`
		}
		if json.Unmarshal(ev.EventData, &d) == nil && d.SceneName != "" {
			c.state.CurrentScene = d.SceneName
		}
	case "StreamStateChanged":
		var d struct {
			OutputActive bool `json:"outputActive"`
		}
		if json.Unmarshal(ev.EventData, &d) == nil {
			c.state.Streaming = d.OutputActive
		}
	case "RecordStateChanged":
		var d struct {
			OutputActive bool `json:"outputActive"`
		}
		if json.Unmarshal(ev.EventData, &d) == nil {
			c.state.Recording = d.OutputActive
		}
	case "InputMuteStateChanged":
		var d struct {
			InputName  string `json:"inputName"`
			InputMuted bool   `json:"inputMuted"`
		}
		if json.Unmarshal(ev.EventData, &d) == nil && d.InputName != "" {
			if c.state.MutedInputs == nil {
				c.state.MutedInputs = make(map[string]bool)
			}
			c.state.MutedInputs[d.InputName] = d.InputMuted
		}
	}
	c.state.UpdatedAt = time.Now().UTC()
	snap := c.cloneStateLocked()
	cb := c.cfg.OnEvent
	c.mu.Unlock()

	if cb != nil {
		cb(Event{Type: ev.EventType, Data: ev.EventData}, snap)
	}
}

func (c *Client) handleDisconnect(conn *websocket.Conn, err error) {
	c.mu.Lock()
	if c.conn != conn {
		c.mu.Unlock()
		return
	}
	cancel := c.cancel
	c.conn = nil
	c.cancel = nil
	c.connCtx = nil
	c.state.Connected = false
	if err != nil && !errors.Is(err, context.Canceled) {
		c.state.LastError = err.Error()
	}
	c.state.UpdatedAt = time.Now().UTC()
	c.failAllPendingLocked(err)
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	_ = conn.Close(websocket.StatusNormalClosure, "disconnect")
}

func (c *Client) failAllPendingLocked(err error) {
	if err == nil {
		err = errors.New("obs disconnected")
	}
	for id, ch := range c.pending {
		ch <- reqResult{err: err}
		delete(c.pending, id)
	}
}

func (c *Client) setError(msg string) {
	c.mu.Lock()
	c.state.LastError = msg
	c.state.UpdatedAt = time.Now().UTC()
	c.mu.Unlock()
}

func readEnvelope(ctx context.Context, conn *websocket.Conn) (wsEnvelope, error) {
	_, data, err := conn.Read(ctx)
	if err != nil {
		return wsEnvelope{}, err
	}
	var env wsEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return wsEnvelope{}, err
	}
	return env, nil
}

func writeEnvelope(ctx context.Context, conn *websocket.Conn, op int, d any) error {
	rawD, err := json.Marshal(d)
	if err != nil {
		return err
	}
	frame, err := json.Marshal(wsEnvelope{Op: op, D: rawD})
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, frame)
}

func newRequestID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
