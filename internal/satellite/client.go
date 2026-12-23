package satellite

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/fsutil"
)

const (
	// PairingStateFileName stores the persisted paired credential metadata (0600).
	PairingStateFileName = "pairing.json"

	defaultPingInterval = 15 * time.Second
	defaultPongTimeout  = 10 * time.Second
	defaultIdleDeadline = defaultPingInterval + defaultPongTimeout
)

// ClientConfig configures a Cyberdeck satellite network client.
type ClientConfig struct {
	HostURL      string
	Identity     *Identity
	Tier         string
	DeviceName   string
	PinnedCertFP string // Optional 64-hex SHA-256 of peer leaf DER certificate (--host-fp)
	HTTPClient   *http.Client
}

// PairOptions configures a pairing request to POST /api/v1/pair/request.
type PairOptions struct {
	PIN             string
	PairToken       string
	RequestedScopes []string
}

// PairResponse captures the credentials returned on HTTP 200 pairing completion.
type PairResponse struct {
	DeviceID           string   `json:"deviceId"`
	Credential         string   `json:"credential"`
	LegacySessionToken string   `json:"legacySessionToken"`
	Scopes             []string `json:"scopes"`
	Owner              bool     `json:"owner"`
	HostID             string   `json:"hostId"`
	HostCertFP         string   `json:"hostCertFp"`
}

// Token returns the preferred bearer credential, falling back to LegacySessionToken if empty.
func (r PairResponse) Token() string {
	if strings.TrimSpace(r.Credential) != "" {
		return r.Credential
	}
	return r.LegacySessionToken
}

// PairingRecord is persisted to stateDir/pairing.json with 0600 permissions.
type PairingRecord struct {
	DeviceID   string `json:"deviceId"`
	HostID     string `json:"hostId,omitempty"`
	HostCertFP string `json:"hostCertFp,omitempty"`
	Credential string `json:"credential"`
}

// SavePairingRecord atomically persists pairing metadata to dir/pairing.json (mode 0600).
func SavePairingRecord(dir string, rec PairingRecord) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("satellite: state directory must not be empty")
	}
	if strings.TrimSpace(rec.Credential) == "" {
		return errors.New("satellite: pairing credential must not be empty")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("satellite: create state dir: %w", err)
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return fmt.Errorf("satellite: marshal pairing state: %w", err)
	}
	data = append(data, '\n')
	path := filepath.Join(dir, PairingStateFileName)
	if err := fsutil.WriteFileAtomic(path, data, 0o600); err != nil {
		return fmt.Errorf("satellite: persist %s: %w", PairingStateFileName, err)
	}
	return nil
}

// LoadPairingRecord reads persisted pairing metadata from dir/pairing.json.
func LoadPairingRecord(dir string) (*PairingRecord, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("satellite: state directory must not be empty")
	}
	raw, err := os.ReadFile(filepath.Join(dir, PairingStateFileName))
	if err != nil {
		return nil, err
	}
	var rec PairingRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, fmt.Errorf("satellite: decode %s: %w", PairingStateFileName, err)
	}
	if strings.TrimSpace(rec.Credential) == "" {
		return nil, fmt.Errorf("satellite: %s missing credential", PairingStateFileName)
	}
	return &rec, nil
}

// ErrPairingPendingApproval is returned when PIN pairing is queued (HTTP 202)
// and awaits explicit Loopback Admin approval.
type ErrPairingPendingApproval struct {
	RequestID string
	ExpiresAt string
	Status    string
}

func (e *ErrPairingPendingApproval) Error() string {
	return fmt.Sprintf(
		"satellite: pairing pending admin approval (requestId=%s, expiresAt=%s); approve requestId via Loopback Admin POST /admin/v1/pairing/approve or pass --pair-token <qr-token>",
		e.RequestID, e.ExpiresAt,
	)
}

// StreamEvent matches transport.Hub's canonical Envelope wire contract.
type StreamEvent struct {
	Type    string          `json:"type"`
	ID      string          `json:"id,omitempty"`
	TS      int64           `json:"ts"`
	Seq     uint64          `json:"seq,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// Client manages pairing and event streaming against a Cyberdeck host's public listener.
type Client struct {
	cfg ClientConfig
}

// NewClient constructs a satellite Client.
func NewClient(cfg ClientConfig) *Client {
	if strings.TrimSpace(cfg.Tier) == "" {
		cfg.Tier = "eink"
	}
	if strings.TrimSpace(cfg.DeviceName) == "" {
		cfg.DeviceName = "cyberdeck-satellite"
	}
	return &Client{cfg: cfg}
}

// NormalizeCertFP validates and normalizes a 64-hex SHA-256 certificate fingerprint.
func NormalizeCertFP(raw string) (string, []byte, error) {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	cleaned = strings.TrimPrefix(cleaned, "sha256:")
	cleaned = strings.ReplaceAll(cleaned, ":", "")
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	if cleaned == "" {
		return "", nil, nil
	}
	decoded, err := hex.DecodeString(cleaned)
	if err != nil || len(decoded) != sha256.Size {
		return "", nil, fmt.Errorf("satellite: invalid --host-fp %q (expected 64-hex SHA-256 leaf DER digest)", raw)
	}
	return cleaned, decoded, nil
}

func (c *Client) httpClient() (*http.Client, error) {
	expectedHex, expectedBytes, err := NormalizeCertFP(c.cfg.PinnedCertFP)
	if err != nil {
		return nil, err
	}

	var tlsCfg *tls.Config
	if len(expectedBytes) == sha256.Size {
		tlsCfg = &tls.Config{
			// Leaf certificate is verified in constant time via SHA-256 DER pinning below.
			InsecureSkipVerify: true, //nolint:gosec
			MinVersion:         tls.VersionTLS12,
			VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
				if len(rawCerts) == 0 {
					return errors.New("satellite: server presented no TLS certificate")
				}
				sum := sha256.Sum256(rawCerts[0])
				if subtle.ConstantTimeCompare(sum[:], expectedBytes) != 1 {
					return fmt.Errorf("satellite: TLS certificate fingerprint mismatch (got %s, want %s)", hex.EncodeToString(sum[:]), expectedHex)
				}
				return nil
			},
		}
	}

	if c.cfg.HTTPClient != nil {
		if tlsCfg == nil {
			return c.cfg.HTTPClient, nil
		}
		cloned := *c.cfg.HTTPClient
		if baseTr, ok := cloned.Transport.(*http.Transport); ok && baseTr != nil {
			tr := baseTr.Clone()
			tr.TLSClientConfig = tlsCfg
			cloned.Transport = tr
		} else if cloned.Transport == nil {
			cloned.Transport = &http.Transport{TLSClientConfig: tlsCfg}
		} else {
			return nil, errors.New("satellite: cannot apply TLS certificate pin to custom non-*http.Transport")
		}
		return &cloned, nil
	}

	if tlsCfg != nil {
		return &http.Client{
			Timeout:   15 * time.Second,
			Transport: &http.Transport{TLSClientConfig: tlsCfg},
		}, nil
	}
	return &http.Client{Timeout: 15 * time.Second}, nil
}

func isCertVerifyError(err error) bool {
	if err == nil {
		return false
	}
	var uaErr x509.UnknownAuthorityError
	var certInvalid x509.CertificateInvalidError
	var hostErr x509.HostnameError
	if errors.As(err, &uaErr) || errors.As(err, &certInvalid) || errors.As(err, &hostErr) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "tls: failed to verify certificate") ||
		strings.Contains(msg, "certificate is not standards compliant")
}

func wrapTLSHint(err error, hasPin bool) error {
	if err == nil || hasPin {
		return err
	}
	if isCertVerifyError(err) {
		return fmt.Errorf("%w (hint: pass --host-fp <64-hex> to pin the host's self-signed TLS certificate)", err)
	}
	return err
}

// ValidateHostURL enforces HTTPS by default unless allowLegacyHTTP is explicitly true.
func ValidateHostURL(rawURL string, allowLegacyHTTP bool) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return errors.New("satellite: host URL is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("satellite: parse host URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
		// Always permitted.
	case "http":
		if !allowLegacyHTTP {
			return errors.New("satellite: plaintext http:// host URL rejected (pass --allow-legacy-http to opt in)")
		}
	default:
		return fmt.Errorf("satellite: unsupported URL scheme %q (expected https or http)", u.Scheme)
	}
	if strings.TrimSpace(u.Host) == "" {
		return errors.New("satellite: host URL must include a host")
	}
	return nil
}

// Pair sends a pairing request to POST /api/v1/pair/request using a one-time QR pairToken
// (returning HTTP 200 PairResponse) or a 6-digit PIN (returning ErrPairingPendingApproval on HTTP 202).
func (c *Client) Pair(ctx context.Context, opts PairOptions) (PairResponse, error) {
	if c.cfg.Identity == nil {
		return PairResponse{}, errors.New("satellite: identity is required to pair")
	}
	pin := strings.TrimSpace(opts.PIN)
	pairToken := strings.TrimSpace(opts.PairToken)
	if pin == "" && pairToken == "" {
		return PairResponse{}, errors.New("satellite: pairing requires --pair-token or --pin")
	}

	hc, err := c.httpClient()
	if err != nil {
		return PairResponse{}, err
	}
	pinnedHex, pinnedBytes, _ := NormalizeCertFP(c.cfg.PinnedCertFP)

	payload := map[string]any{
		"deviceName":   c.cfg.DeviceName,
		"deviceType":   "satellite",
		"pin":          pin,
		"pairToken":    pairToken,
		"clientPubKey": c.cfg.Identity.PublicKeyBase64(),
		"fingerprint":  c.cfg.Identity.DeviceID,
	}
	if len(opts.RequestedScopes) > 0 {
		payload["requestedScopes"] = opts.RequestedScopes
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return PairResponse{}, fmt.Errorf("satellite: marshal pairing request: %w", err)
	}

	endpoint := strings.TrimRight(c.cfg.HostURL, "/") + "/api/v1/pair/request"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return PairResponse{}, fmt.Errorf("satellite: build pairing request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := hc.Do(req)
	if err != nil {
		return PairResponse{}, fmt.Errorf("satellite: pairing request failed: %w", wrapTLSHint(err, len(pinnedBytes) > 0))
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return PairResponse{}, fmt.Errorf("satellite: read pairing response: %w", err)
	}
	if resp.StatusCode == http.StatusAccepted {
		var pending struct {
			Status    string `json:"status"`
			RequestID string `json:"requestId"`
			ExpiresAt string `json:"expiresAt"`
		}
		if err := json.Unmarshal(respBody, &pending); err != nil {
			return PairResponse{}, fmt.Errorf("satellite: decode pending pairing response: %w", err)
		}
		return PairResponse{}, &ErrPairingPendingApproval{
			RequestID: pending.RequestID,
			ExpiresAt: pending.ExpiresAt,
			Status:    pending.Status,
		}
	}
	if resp.StatusCode != http.StatusOK {
		return PairResponse{}, fmt.Errorf("satellite: pairing rejected (%d): %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	var out PairResponse
	if err := json.Unmarshal(respBody, &out); err != nil {
		return PairResponse{}, fmt.Errorf("satellite: decode pairing response: %w", err)
	}
	if strings.TrimSpace(out.Token()) == "" {
		return PairResponse{}, errors.New("satellite: pairing response missing credential")
	}
	if len(pinnedBytes) == sha256.Size && strings.TrimSpace(out.HostCertFP) != "" {
		respHex, respBytes, fpErr := NormalizeCertFP(out.HostCertFP)
		if fpErr != nil || subtle.ConstantTimeCompare(respBytes, pinnedBytes) != 1 {
			return PairResponse{}, fmt.Errorf("satellite: hostCertFp mismatch in pairing response (got %q, want %q)", respHex, pinnedHex)
		}
	}
	return out, nil
}

// OutboundCommand is a command envelope pushed from a paired satellite to the host
// (e.g. satellite.report or satellite.event) over WebSocket or HTTP fallback.
type OutboundCommand struct {
	ID       string         `json:"id,omitempty"`
	Action   string         `json:"action"`
	Target   string         `json:"target,omitempty"`
	Params   map[string]any `json:"params,omitempty"`
	ArmToken string         `json:"armToken,omitempty"`
}

// Stream connects to the host's /api/v1/ws stream using github.com/coder/websocket,
// falling back to /api/v1/poll if WebSocket upgrade is unavailable.
func (c *Client) Stream(ctx context.Context, token string, onEvent func(StreamEvent)) error {
	return c.StreamBidirectional(ctx, token, nil, onEvent)
}

// StreamBidirectional maintains a bidirectional paired channel to the host over
// github.com/coder/websocket (with HTTP poll + POST /api/v1/command fallback).
func (c *Client) StreamBidirectional(ctx context.Context, token string, outbound <-chan OutboundCommand, onEvent func(StreamEvent)) error {
	if strings.TrimSpace(token) == "" {
		return errors.New("satellite: bearer token is required to stream")
	}
	if onEvent == nil {
		onEvent = func(StreamEvent) {}
	}

	hc, err := c.httpClient()
	if err != nil {
		return err
	}

	wsURL, err := buildWSURL(c.cfg.HostURL)
	if err != nil {
		return err
	}

	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+token)

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient: hc,
		HTTPHeader: headers,
	})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if isTerminalTLSError(err) {
			return wrapTLSHint(err, strings.TrimSpace(c.cfg.PinnedCertFP) != "")
		}
		return c.streamPoll(ctx, hc, token, outbound, onEvent)
	}
	defer conn.Close(websocket.StatusNormalClosure, "shutdown")
	conn.SetReadLimit(256 * 1024)

	wsCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()

	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())

	// Enforce Rule 2 idle keepalive deadline (ping_interval + pong_timeout = 25s).
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(defaultPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-wsCtx.Done():
				return
			case <-ticker.C:
				if time.Since(time.Unix(0, lastActivity.Load())) > defaultIdleDeadline {
					cancel()
					return
				}
				pCtx, pCancel := context.WithTimeout(wsCtx, defaultPongTimeout)
				pingErr := conn.Ping(pCtx)
				pCancel()
				if pingErr != nil {
					if time.Since(time.Unix(0, lastActivity.Load())) > defaultIdleDeadline {
						cancel()
						return
					}
				} else {
					lastActivity.Store(time.Now().UnixNano())
				}
			}
		}
	}()

	// Forward outbound satellite reports/events over the paired WebSocket.
	if outbound != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-wsCtx.Done():
					return
				case cmd, ok := <-outbound:
					if !ok {
						return
					}
					wCtx, wCancel := context.WithTimeout(wsCtx, 5*time.Second)
					wErr := wsjson.Write(wCtx, conn, cmd)
					wCancel()
					if wErr != nil {
						cancel()
						return
					}
				}
			}
		}()
	}

	for {
		var ev StreamEvent
		if err := wsjson.Read(wsCtx, conn, &ev); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		lastActivity.Store(time.Now().UnixNano())
		onEvent(ev)
	}
}

func (c *Client) postCommand(ctx context.Context, hc *http.Client, token string, cmd OutboundCommand) error {
	raw, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(c.cfg.HostURL, "/") + "/api/v1/command"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("satellite: command rejected (%d)", resp.StatusCode)
	}
	return nil
}

func (c *Client) streamPoll(ctx context.Context, hc *http.Client, token string, outbound <-chan OutboundCommand, onEvent func(StreamEvent)) error {
	base := strings.TrimRight(c.cfg.HostURL, "/") + "/api/v1/poll"
	var lastSeq uint64
	hasPin := strings.TrimSpace(c.cfg.PinnedCertFP) != ""
	pollCtx, pollCancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer pollCancel()

	if outbound != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-pollCtx.Done():
					return
				case cmd, ok := <-outbound:
					if !ok {
						return
					}
					if err := c.postCommand(pollCtx, hc, token, cmd); err != nil {
						if strings.Contains(err.Error(), "rejected (401)") {
							pollCancel()
							return
						}
					}
				}
			}
		}()
	}

	for {
		pollURL := base + "?since=" + strconv.FormatUint(lastSeq, 10) + "&timeout=3000"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, pollURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := hc.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if isTerminalTLSError(err) {
				return wrapTLSHint(err, hasPin)
			}
		} else {
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
			resp.Body.Close()

			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				return fmt.Errorf("satellite: poll rejected (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
			}
			if readErr == nil && resp.StatusCode == http.StatusOK {
				var batch struct {
					Seq    uint64        `json:"seq"`
					Events []StreamEvent `json:"events"`
				}
				if err := json.Unmarshal(body, &batch); err == nil {
					if batch.Seq > lastSeq {
						lastSeq = batch.Seq
					}
					for _, ev := range batch.Events {
						if ev.Seq > lastSeq {
							lastSeq = ev.Seq
						}
						onEvent(ev)
					}
					continue
				}
			}
		}

		timer := time.NewTimer(1 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func isTerminalTLSError(err error) bool {
	if err == nil {
		return false
	}
	return isCertVerifyError(err) ||
		strings.Contains(err.Error(), "TLS certificate fingerprint mismatch")
}

func buildWSURL(rawHost string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawHost))
	if err != nil {
		return "", fmt.Errorf("satellite: parse host URL: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	default:
		return "", fmt.Errorf("satellite: unsupported scheme %q for websocket", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v1/ws"
	return u.String(), nil
}
