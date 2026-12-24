package mirror

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/infra/discovery"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/pion/webrtc/v4"
)

const (
	// WebRTCDataChannelLabel is the encrypted SCTP DataChannel label used for JPEG frame streaming.
	WebRTCDataChannelLabel = "cyberdeck-mirror"

	// WebRTCTransportName is the transport identifier returned in SDP answer responses.
	WebRTCTransportName = "webrtc-datachannel"

	// WebRTCFrameMagic0 and WebRTCFrameMagic1 identify Cyberdeck mirror binary chunks ("CM").
	WebRTCFrameMagic0 byte = 0x43
	WebRTCFrameMagic1 byte = 0x4D

	// WebRTCFrameHeaderSize is the fixed 12-byte big-endian binary chunk header size.
	WebRTCFrameHeaderSize = 12

	// WebRTCMaxChunkPayload bounds each SCTP DataChannel binary message payload.
	WebRTCMaxChunkPayload = 16384

	// DefaultMaxWebRTCPeers caps concurrent active WebRTC mirroring peer connections.
	DefaultMaxWebRTCPeers = 4

	// DefaultWebRTCHandshakeTimeout bounds how long a newly registered session
	// may remain unconnected before being reaped.
	DefaultWebRTCHandshakeTimeout = 20 * time.Second

	defaultWebRTCWidth         = 800
	maxWebRTCWidth             = 1920
	defaultWebRTCFPS           = 8
	maxWebRTCFPS               = 15
	defaultWebRTCQuality       = 65
	maxWebRTCQuality           = 95
	defaultGatherTimeout       = 3 * time.Second
	defaultCaptureErrThreshold = 3
	maxBufferedBytes           = 1 << 20 // 1 MiB backpressure cap per DataChannel
	dataChannelFallbackDelay   = 250 * time.Millisecond
	maxWebRTCSDPBytes          = 128 * 1024 // 128 KiB cap on client SDP offers
)

var (
	// ErrWebRTCCapacity is returned when all concurrent WebRTC peer connection slots are in use.
	ErrWebRTCCapacity = errors.New("webrtc capacity reached")

	// ErrWebRTCClosed is returned when operations are attempted on a closed WebRTCManager.
	ErrWebRTCClosed = errors.New("webrtc manager closed")

	// ErrWebRTCMirrorUnavailable is returned when no MirrorProvider is configured.
	ErrWebRTCMirrorUnavailable = errors.New("mirror provider unavailable")

	// ErrWebRTCInvalidOffer is the sentinel wrapped by WebRTCValidationError.
	ErrWebRTCInvalidOffer = errors.New("invalid webrtc offer")
)

// WebRTCValidationError represents a client-supplied WebRTC signaling validation error (400).
type WebRTCValidationError struct {
	Message string
}

func (e *WebRTCValidationError) Error() string {
	return e.Message
}

func (e *WebRTCValidationError) Unwrap() error {
	return ErrWebRTCInvalidOffer
}

// WebRTCOfferRequest carries an SDP offer and capture parameters for WebRTC mirroring.
type WebRTCOfferRequest struct {
	Type    string    `json:"type"`
	SDP     string    `json:"sdp"`
	Display string    `json:"display,omitempty"`
	W       int       `json:"w,omitempty"`
	FPS     int       `json:"fps,omitempty"`
	Q       int       `json:"q,omitempty"`
	Crop    *CropRect `json:"crop,omitempty"`
}

// WebRTCAnswerResponse carries the SDP answer and DataChannel session metadata.
type WebRTCAnswerResponse struct {
	Type       string   `json:"type"`
	SDP        string   `json:"sdp"`
	SessionID  string   `json:"sessionId"`
	Transport  string   `json:"transport"`
	Channel    string   `json:"channel"`
	ICEServers []string `json:"iceServers"`
}

var excludedWebRTCIfPrefixes = []string{
	"docker",
	"br-",
	"veth",
	"virbr",
	"vmnet",
	"vboxnet",
	"wsl",
	"vethernet",
	"cni",
	"flannel",
	"kube",
	"podman",
}

var tailscaleTunnelIfPrefixes = []string{
	"tailscale",
	"utun",
	"wg",
}

// InterfaceFilter filters network interfaces for ICE candidate gathering.
// It excludes virtual bridge/container interfaces while permitting physical LAN
// interfaces, Tailscale tunnel interfaces carrying a Tailscale CGNAT IP, and loopback (lo, lo0).
func InterfaceFilter(name string) bool {
	return interfaceFilterWithLookup(name, interfaceAddrsByName)
}

func interfaceFilterWithLookup(name string, lookupAddrs func(string) ([]net.Addr, error)) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	if low == "lo" || low == "lo0" {
		return true
	}
	for _, prefix := range excludedWebRTCIfPrefixes {
		if strings.HasPrefix(low, prefix) {
			return false
		}
	}
	for _, prefix := range tailscaleTunnelIfPrefixes {
		if strings.HasPrefix(low, prefix) {
			return interfaceHasTailscaleIP(name, lookupAddrs)
		}
	}
	return true
}

func interfaceAddrsByName(name string) ([]net.Addr, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return nil, err
	}
	return iface.Addrs()
}

func interfaceHasTailscaleIP(name string, lookupAddrs func(string) ([]net.Addr, error)) bool {
	if lookupAddrs == nil {
		return false
	}
	addrs, err := lookupAddrs(name)
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		var ip net.IP
		switch v := addr.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip != nil && discovery.IsTailscaleIP(ip) {
			return true
		}
	}
	return false
}

// NewWebRTCSettingEngine builds the pure-Go LAN + Tailscale + loopback ICE SettingEngine.
func NewWebRTCSettingEngine() webrtc.SettingEngine {
	var se webrtc.SettingEngine
	se.SetNetworkTypes([]webrtc.NetworkType{
		webrtc.NetworkTypeUDP4,
		webrtc.NetworkTypeTCP4,
	})
	se.SetIncludeLoopbackCandidate(true)
	se.SetInterfaceFilter(InterfaceFilter)
	return se
}

// WebRTCManagerConfig configures optional WebRTCManager behavior.
type WebRTCManagerConfig struct {
	// HandshakeTimeout bounds how long a newly registered session may wait for
	// peer connection or DataChannel open before being reaped. Non-positive
	// values default to DefaultWebRTCHandshakeTimeout.
	HandshakeTimeout time.Duration
}

// WebRTCManager manages pure-Go WebRTC DataChannel screen-mirroring sessions.
type WebRTCManager struct {
	provider         providers.MirrorProvider
	logger           *slog.Logger
	api              *webrtc.API
	maxPeers         int
	gatherTimeout    time.Duration
	handshakeTimeout time.Duration

	rootCtx    context.Context
	rootCancel context.CancelFunc

	mu      sync.Mutex
	closed  bool
	pending int
	peers   map[string]*webrtcSession
	wg      sync.WaitGroup
}

type webrtcSession struct {
	id                string
	pc                *webrtc.PeerConnection
	ctx               context.Context
	cancel            context.CancelFunc
	closeOnce         sync.Once
	dcStarted         atomic.Bool
	handshakeDone     chan struct{}
	handshakeStopOnce sync.Once
}

func (s *webrtcSession) stopHandshakeTimer() {
	s.handshakeStopOnce.Do(func() {
		close(s.handshakeDone)
	})
}

// NewWebRTCManager constructs a WebRTCManager backed by the given MirrorProvider.
func NewWebRTCManager(provider providers.MirrorProvider, logger *slog.Logger) *WebRTCManager {
	return NewWebRTCManagerWithConfig(provider, logger, WebRTCManagerConfig{})
}

// NewWebRTCManagerWithConfig constructs a WebRTCManager with explicit configuration.
func NewWebRTCManagerWithConfig(provider providers.MirrorProvider, logger *slog.Logger, cfg WebRTCManagerConfig) *WebRTCManager {
	if logger == nil {
		logger = slog.Default()
	}
	handshakeTimeout := cfg.HandshakeTimeout
	if handshakeTimeout <= 0 {
		handshakeTimeout = DefaultWebRTCHandshakeTimeout
	}
	se := NewWebRTCSettingEngine()
	api := webrtc.NewAPI(webrtc.WithSettingEngine(se))
	rootCtx, rootCancel := context.WithCancel(context.Background())
	return &WebRTCManager{
		provider:         provider,
		logger:           logger,
		api:              api,
		maxPeers:         DefaultMaxWebRTCPeers,
		gatherTimeout:    defaultGatherTimeout,
		handshakeTimeout: handshakeTimeout,
		rootCtx:          rootCtx,
		rootCancel:       rootCancel,
		peers:            make(map[string]*webrtcSession),
	}
}

// ActiveCount returns the number of currently active or negotiating WebRTC peer sessions.
func (m *WebRTCManager) ActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.peers) + m.pending
}

// HandleOffer validates an SDP offer, negotiates an answer without external STUN/TURN,
// waits up to 3s for ICE gathering, and streams JPEG frames on "cyberdeck-mirror".
func (m *WebRTCManager) HandleOffer(ctx context.Context, req WebRTCOfferRequest) (WebRTCAnswerResponse, error) {
	if m.provider == nil {
		return WebRTCAnswerResponse{}, ErrWebRTCMirrorUnavailable
	}
	normReq, err := normalizeAndValidateOffer(req)
	if err != nil {
		return WebRTCAnswerResponse{}, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return WebRTCAnswerResponse{}, ErrWebRTCClosed
	}
	if len(m.peers)+m.pending >= m.maxPeers {
		m.mu.Unlock()
		return WebRTCAnswerResponse{}, ErrWebRTCCapacity
	}
	m.pending++
	m.mu.Unlock()

	sessionID, err := newSessionID()
	if err != nil {
		m.releasePending()
		return WebRTCAnswerResponse{}, fmt.Errorf("generate session id: %w", err)
	}

	pc, err := m.api.NewPeerConnection(webrtc.Configuration{ICEServers: nil})
	if err != nil {
		m.releasePending()
		return WebRTCAnswerResponse{}, fmt.Errorf("create peer connection: %w", err)
	}

	sessCtx, sessCancel := context.WithCancel(m.rootCtx)
	sess := &webrtcSession{
		id:            sessionID,
		pc:            pc,
		ctx:           sessCtx,
		cancel:        sessCancel,
		handshakeDone: make(chan struct{}),
	}

	m.mu.Lock()
	m.pending--
	if m.closed {
		m.mu.Unlock()
		sessCancel()
		_ = pc.Close()
		return WebRTCAnswerResponse{}, ErrWebRTCClosed
	}
	m.peers[sessionID] = sess
	m.mu.Unlock()

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		switch state {
		case webrtc.PeerConnectionStateConnected:
			sess.stopHandshakeTimer()
			m.scheduleDataChannelFallback(sess, normReq)
		case webrtc.PeerConnectionStateClosed,
			webrtc.PeerConnectionStateFailed,
			webrtc.PeerConnectionStateDisconnected:
			m.reapSession(sessionID)
		}
	})

	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc == nil || dc.Label() != WebRTCDataChannelLabel {
			return
		}
		m.attachDataChannel(sess, dc, normReq)
	})

	offer := webrtc.SessionDescription{
		Type: webrtc.SDPTypeOffer,
		SDP:  normReq.SDP,
	}
	if err := pc.SetRemoteDescription(offer); err != nil {
		m.reapSession(sessionID)
		return WebRTCAnswerResponse{}, &WebRTCValidationError{Message: "invalid sdp offer: " + err.Error()}
	}

	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		m.reapSession(sessionID)
		return WebRTCAnswerResponse{}, fmt.Errorf("create sdp answer: %w", err)
	}

	gatherComplete := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		m.reapSession(sessionID)
		return WebRTCAnswerResponse{}, fmt.Errorf("set local description: %w", err)
	}

	timer := time.NewTimer(m.gatherTimeout)
	defer timer.Stop()
	select {
	case <-gatherComplete:
	case <-timer.C:
	case <-ctx.Done():
		m.reapSession(sessionID)
		return WebRTCAnswerResponse{}, ctx.Err()
	case <-m.rootCtx.Done():
		m.reapSession(sessionID)
		return WebRTCAnswerResponse{}, ErrWebRTCClosed
	case <-sess.ctx.Done():
		m.reapSession(sessionID)
		if m.rootCtx.Err() != nil {
			return WebRTCAnswerResponse{}, ErrWebRTCClosed
		}
		return WebRTCAnswerResponse{}, context.DeadlineExceeded
	}

	// Start the idle handshake timer only after SDP creation & ICE gathering succeed,
	// so heavy CPU load during candidate gathering never prematurely reaps the session.
	m.mu.Lock()
	_, stillActive := m.peers[sessionID]
	if m.closed {
		m.mu.Unlock()
		return WebRTCAnswerResponse{}, ErrWebRTCClosed
	}
	if !stillActive || sess.ctx.Err() != nil {
		m.mu.Unlock()
		return WebRTCAnswerResponse{}, context.DeadlineExceeded
	}
	m.wg.Add(1)
	m.mu.Unlock()
	go m.waitHandshakeTimeout(sess)

	localDesc := pc.LocalDescription()
	if localDesc == nil {
		localDesc = &answer
	}

	return WebRTCAnswerResponse{
		Type:       "answer",
		SDP:        localDesc.SDP,
		SessionID:  sessionID,
		Transport:  WebRTCTransportName,
		Channel:    WebRTCDataChannelLabel,
		ICEServers: []string{},
	}, nil
}

// Close terminates all active peer connections and waits for all background goroutines to exit.
func (m *WebRTCManager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		m.wg.Wait()
		return nil
	}
	m.closed = true
	sessions := make([]*webrtcSession, 0, len(m.peers))
	for id, sess := range m.peers {
		sessions = append(sessions, sess)
		delete(m.peers, id)
	}
	m.mu.Unlock()

	m.rootCancel()

	var firstErr error
	for _, sess := range sessions {
		sess.stopHandshakeTimer()
		sess.cancel()
		sess.closeOnce.Do(func() {
			if err := sess.pc.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		})
	}

	m.wg.Wait()
	return firstErr
}

func (m *WebRTCManager) releasePending() {
	m.mu.Lock()
	if m.pending > 0 {
		m.pending--
	}
	m.mu.Unlock()
}

func (m *WebRTCManager) reapSession(sessionID string) {
	m.mu.Lock()
	sess, ok := m.peers[sessionID]
	if ok {
		delete(m.peers, sessionID)
	}
	canSpawn := !m.closed
	if ok && canSpawn {
		m.wg.Add(1)
	}
	m.mu.Unlock()

	if !ok {
		return
	}
	sess.stopHandshakeTimer()
	sess.cancel()
	if canSpawn {
		go func() {
			defer m.wg.Done()
			sess.closeOnce.Do(func() {
				_ = sess.pc.Close()
			})
		}()
		return
	}
	sess.closeOnce.Do(func() {
		_ = sess.pc.Close()
	})
}

func (m *WebRTCManager) waitHandshakeTimeout(sess *webrtcSession) {
	defer m.wg.Done()
	timeout := m.handshakeTimeout
	if timeout <= 0 {
		timeout = DefaultWebRTCHandshakeTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-sess.handshakeDone:
		return
	case <-sess.ctx.Done():
		return
	case <-timer.C:
		m.logger.Debug("webrtc handshake timeout; reaping session", "sessionId", sess.id)
		m.reapSession(sess.id)
	}
}

func (m *WebRTCManager) scheduleDataChannelFallback(sess *webrtcSession, req WebRTCOfferRequest) {
	if sess.dcStarted.Load() {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.wg.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.wg.Done()
		timer := time.NewTimer(dataChannelFallbackDelay)
		defer timer.Stop()
		select {
		case <-sess.ctx.Done():
			return
		case <-timer.C:
		}
		if sess.dcStarted.Load() {
			return
		}
		if sess.pc.ConnectionState() != webrtc.PeerConnectionStateConnected {
			return
		}
		dc, err := sess.pc.CreateDataChannel(WebRTCDataChannelLabel, nil)
		if err != nil {
			return
		}
		m.attachDataChannel(sess, dc, req)
	}()
}

func (m *WebRTCManager) attachDataChannel(sess *webrtcSession, dc *webrtc.DataChannel, req WebRTCOfferRequest) {
	var openOnce sync.Once
	start := func() {
		openOnce.Do(func() {
			sess.stopHandshakeTimer()
			if !sess.dcStarted.CompareAndSwap(false, true) {
				return
			}
			m.mu.Lock()
			if m.closed || sess.ctx.Err() != nil {
				m.mu.Unlock()
				return
			}
			m.wg.Add(1)
			m.mu.Unlock()

			go func() {
				defer m.wg.Done()
				m.streamFrames(sess, dc, req)
			}()
		})
	}

	dc.OnClose(func() {
		m.reapSession(sess.id)
	})
	dc.OnError(func(err error) {
		m.logger.Debug("webrtc datachannel error", "sessionId", sess.id, "error", err)
		m.reapSession(sess.id)
	})
	dc.OnOpen(start)
	if dc.ReadyState() == webrtc.DataChannelStateOpen {
		start()
	}
}

func (m *WebRTCManager) streamFrames(sess *webrtcSession, dc *webrtc.DataChannel, req WebRTCOfferRequest) {
	interval := time.Second / time.Duration(req.FPS)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var frameID uint32
	consecutiveErrors := 0
	sentError := false

	for {
		if sess.ctx.Err() != nil {
			return
		}
		if dc.ReadyState() != webrtc.DataChannelStateOpen {
			return
		}
		if dc.BufferedAmount() <= maxBufferedBytes {
			jpg, err := m.provider.CaptureJPEG(sess.ctx, req.W, req.Q)
			if err != nil {
				if sess.ctx.Err() != nil {
					return
				}
				consecutiveErrors++
				if consecutiveErrors >= defaultCaptureErrThreshold && !sentError {
					if sendErr := sendMirrorError(dc, err.Error()); sendErr != nil {
						m.reapSession(sess.id)
						return
					}
					sentError = true
				}
			} else if len(jpg) > 0 {
				var cropErr error
				if req.Crop != nil {
					jpg, cropErr = CropJPEG(jpg, *req.Crop, req.Q)
				}
				if cropErr != nil {
					consecutiveErrors++
					if consecutiveErrors >= defaultCaptureErrThreshold && !sentError {
						if sendErr := sendMirrorError(dc, cropErr.Error()); sendErr != nil {
							m.reapSession(sess.id)
							return
						}
						sentError = true
					}
				} else {
					consecutiveErrors = 0
					sentError = false
					frameID++
					if err := sendChunkedJPEG(dc, frameID, jpg); err != nil {
						m.reapSession(sess.id)
						return
					}
				}
			}
		}

		select {
		case <-sess.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func sendChunkedJPEG(dc *webrtc.DataChannel, frameID uint32, jpg []byte) error {
	totalChunks := (len(jpg) + WebRTCMaxChunkPayload - 1) / WebRTCMaxChunkPayload
	if totalChunks == 0 || totalChunks > 0xFFFF {
		return fmt.Errorf("invalid frame chunk count: %d", totalChunks)
	}
	pkt := make([]byte, WebRTCFrameHeaderSize+WebRTCMaxChunkPayload)
	for chunkIdx := 0; chunkIdx < totalChunks; chunkIdx++ {
		start := chunkIdx * WebRTCMaxChunkPayload
		end := start + WebRTCMaxChunkPayload
		if end > len(jpg) {
			end = len(jpg)
		}
		payloadLen := end - start

		pkt[0] = WebRTCFrameMagic0
		pkt[1] = WebRTCFrameMagic1
		binary.BigEndian.PutUint32(pkt[2:6], frameID)
		binary.BigEndian.PutUint16(pkt[6:8], uint16(chunkIdx))
		binary.BigEndian.PutUint16(pkt[8:10], uint16(totalChunks))
		binary.BigEndian.PutUint16(pkt[10:12], 0)
		copy(pkt[WebRTCFrameHeaderSize:], jpg[start:end])

		if err := dc.Send(pkt[:WebRTCFrameHeaderSize+payloadLen]); err != nil {
			return err
		}
	}
	return nil
}

func sendMirrorError(dc *webrtc.DataChannel, reason string) error {
	payload, err := json.Marshal(struct {
		Type  string `json:"type"`
		Error string `json:"error"`
	}{
		Type:  "mirror.error",
		Error: reason,
	})
	if err != nil {
		return err
	}
	return dc.SendText(string(payload))
}

func normalizeAndValidateOffer(req WebRTCOfferRequest) (WebRTCOfferRequest, error) {
	if len(req.SDP) > maxWebRTCSDPBytes {
		return WebRTCOfferRequest{}, &WebRTCValidationError{Message: "sdp exceeds maximum size"}
	}
	if strings.TrimSpace(req.SDP) == "" {
		return WebRTCOfferRequest{}, &WebRTCValidationError{Message: "sdp is required"}
	}
	typ := strings.TrimSpace(req.Type)
	if typ != "" && typ != "offer" {
		return WebRTCOfferRequest{}, &WebRTCValidationError{Message: "type must be \"offer\""}
	}
	if req.Crop != nil {
		if err := req.Crop.Validate(); err != nil {
			return WebRTCOfferRequest{}, &WebRTCValidationError{Message: "invalid crop: " + err.Error()}
		}
		cp := *req.Crop
		req.Crop = &cp
	}
	req.Type = "offer"
	req.W = clampOrDefault(req.W, defaultWebRTCWidth, 1, maxWebRTCWidth)
	req.FPS = clampOrDefault(req.FPS, defaultWebRTCFPS, 1, maxWebRTCFPS)
	req.Q = clampOrDefault(req.Q, defaultWebRTCQuality, 1, maxWebRTCQuality)
	return req, nil
}

func clampOrDefault(v, def, minVal, maxVal int) int {
	if v == 0 {
		return def
	}
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func newSessionID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
