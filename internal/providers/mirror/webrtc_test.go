package mirror

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/pion/webrtc/v4"
)

type recordingMirror struct {
	mu      sync.Mutex
	calls   int
	lastW   int
	lastQ   int
	data    []byte
	err     error
	errOnce error
}

func (m *recordingMirror) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: m.err == nil, Backend: "mock"}
}

func (m *recordingMirror) Displays() []string {
	return []string{"mock-0"}
}

func (m *recordingMirror) CaptureJPEG(ctx context.Context, maxW, quality int) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	m.lastW = maxW
	m.lastQ = quality
	if m.errOnce != nil {
		err := m.errOnce
		m.errOnce = nil
		return nil, err
	}
	if m.err != nil {
		return nil, m.err
	}
	out := make([]byte, len(m.data))
	copy(out, m.data)
	return out, nil
}

func (m *recordingMirror) snapshotCalls() (calls, w, q int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls, m.lastW, m.lastQ
}

func createClientLoopbackPeer(t *testing.T, createDC bool) (*webrtc.PeerConnection, *webrtc.DataChannel, WebRTCOfferRequest) {
	t.Helper()
	se := webrtc.SettingEngine{}
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeTCP4})
	se.SetIncludeLoopbackCandidate(true)
	se.SetInterfaceFilter(func(name string) bool {
		return name == "lo" || name == "lo0" || InterfaceFilter(name)
	})
	api := webrtc.NewAPI(webrtc.WithSettingEngine(se))
	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: nil})
	if err != nil {
		t.Fatalf("client NewPeerConnection: %v", err)
	}
	t.Cleanup(func() {
		_ = pc.Close()
	})

	var dc *webrtc.DataChannel
	if createDC {
		dc, err = pc.CreateDataChannel(WebRTCDataChannelLabel, nil)
		if err != nil {
			t.Fatalf("client CreateDataChannel: %v", err)
		}
	}

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatalf("client CreateOffer: %v", err)
	}
	gatherDone := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatalf("client SetLocalDescription: %v", err)
	}
	select {
	case <-gatherDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("client ICE gathering timed out")
	}

	local := pc.LocalDescription()
	return pc, dc, WebRTCOfferRequest{
		Type: "offer",
		SDP:  local.SDP,
	}
}

func TestInterfaceFilter(t *testing.T) {
	t.Parallel()

	excluded := []string{
		"",
		"docker0",
		"br-abc123",
		"veth1234",
		"virbr0",
		"vmnet8",
		"vboxnet0",
		"wsl0",
		"vEthernet (Default Switch)",
		"cni0",
		"flannel.1",
		"kube-ipvs0",
		"podman0",
	}
	for _, ifName := range excluded {
		if interfaceFilterWithLookup(ifName, nil) {
			t.Fatalf("expected interface %q to be excluded", ifName)
		}
	}

	permitted := []string{"lo", "lo0", "eth0", "en0", "wlan0", "enp3s0", "Ethernet"}
	for _, ifName := range permitted {
		if !interfaceFilterWithLookup(ifName, nil) {
			t.Fatalf("expected interface %q to be permitted", ifName)
		}
	}

	tsLookup := func(name string) ([]net.Addr, error) {
		switch name {
		case "tailscale0", "utun4", "wg0":
			return []net.Addr{&net.IPNet{IP: net.ParseIP("100.80.12.34"), Mask: net.CIDRMask(32, 32)}}, nil
		case "utun5", "wg1":
			return []net.Addr{&net.IPNet{IP: net.ParseIP("10.99.0.2"), Mask: net.CIDRMask(24, 32)}}, nil
		case "utun6":
			// Explicitly excluded CGNAT range inside 100.64.0.0/10 per discovery.IsTailscaleIP
			return []net.Addr{&net.IPNet{IP: net.ParseIP("100.100.100.5"), Mask: net.CIDRMask(32, 32)}}, nil
		default:
			return nil, errors.New("not found")
		}
	}

	for _, tsIf := range []string{"tailscale0", "utun4", "wg0"} {
		if !interfaceFilterWithLookup(tsIf, tsLookup) {
			t.Fatalf("expected Tailscale interface %q with Tailscale IP to be permitted", tsIf)
		}
	}
	for _, nonTSIf := range []string{"utun5", "wg1", "utun6", "tailscale1"} {
		if interfaceFilterWithLookup(nonTSIf, tsLookup) {
			t.Fatalf("expected non-Tailscale tunnel %q to be excluded", nonTSIf)
		}
	}
}

func TestNormalizeAndValidateOffer(t *testing.T) {
	t.Parallel()

	t.Run("rejects empty sdp", func(t *testing.T) {
		t.Parallel()
		_, err := normalizeAndValidateOffer(WebRTCOfferRequest{Type: "offer", SDP: "   "})
		var valErr *WebRTCValidationError
		if !errors.As(err, &valErr) || !errors.Is(err, ErrWebRTCInvalidOffer) {
			t.Fatalf("expected WebRTCValidationError, got %v", err)
		}
	})

	t.Run("rejects oversized sdp", func(t *testing.T) {
		t.Parallel()
		big := string(bytes.Repeat([]byte("a"), maxWebRTCSDPBytes+1))
		_, err := normalizeAndValidateOffer(WebRTCOfferRequest{Type: "offer", SDP: big})
		var valErr *WebRTCValidationError
		if !errors.As(err, &valErr) {
			t.Fatalf("expected WebRTCValidationError for oversized SDP, got %v", err)
		}
	})

	t.Run("rejects non-offer type", func(t *testing.T) {
		t.Parallel()
		_, err := normalizeAndValidateOffer(WebRTCOfferRequest{Type: "answer", SDP: "v=0\r\n"})
		var valErr *WebRTCValidationError
		if !errors.As(err, &valErr) {
			t.Fatalf("expected WebRTCValidationError, got %v", err)
		}
	})

	t.Run("defaults and clamps parameters", func(t *testing.T) {
		t.Parallel()
		got, err := normalizeAndValidateOffer(WebRTCOfferRequest{SDP: "v=0\r\n"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Type != "offer" || got.W != 800 || got.FPS != 8 || got.Q != 65 {
			t.Fatalf("unexpected defaults: %+v", got)
		}

		clampedHigh, err := normalizeAndValidateOffer(WebRTCOfferRequest{
			Type: "offer",
			SDP:  "v=0\r\n",
			W:    9999,
			FPS:  120,
			Q:    100,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if clampedHigh.W != 1920 || clampedHigh.FPS != 15 || clampedHigh.Q != 95 {
			t.Fatalf("unexpected high clamp: %+v", clampedHigh)
		}

		clampedLow, err := normalizeAndValidateOffer(WebRTCOfferRequest{
			Type: "offer",
			SDP:  "v=0\r\n",
			W:    -5,
			FPS:  -1,
			Q:    -10,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if clampedLow.W != 1 || clampedLow.FPS != 1 || clampedLow.Q != 1 {
			t.Fatalf("unexpected low clamp: %+v", clampedLow)
		}
	})
}

func TestWebRTCManager_LoopbackStreamAndReassembly(t *testing.T) {
	t.Parallel()

	// Build a deterministic JPEG-like payload spanning 3 chunks (> 2 * 16384 bytes).
	payload := make([]byte, WebRTCMaxChunkPayload*2+777)
	payload[0] = 0xFF
	payload[1] = 0xD8
	for i := 2; i < len(payload)-2; i++ {
		payload[i] = byte((i * 31) & 0xFF)
	}
	payload[len(payload)-2] = 0xFF
	payload[len(payload)-1] = 0xD9

	mock := &recordingMirror{data: payload}
	mgr := NewWebRTCManager(mock, nil)
	defer func() {
		if err := mgr.Close(); err != nil {
			t.Fatalf("mgr.Close: %v", err)
		}
	}()

	clientPC, clientDC, offerReq := createClientLoopbackPeer(t, true)
	offerReq.W = 4096 // clamped to 1920
	offerReq.FPS = 15
	offerReq.Q = 99 // clamped to 95

	type chunkAccumulator struct {
		total int
		parts map[int][]byte
	}
	frames := make(map[uint32]*chunkAccumulator)
	reassembledCh := make(chan []byte, 4)

	clientDC.OnMessage(func(msg webrtc.DataChannelMessage) {
		if msg.IsString || len(msg.Data) < WebRTCFrameHeaderSize {
			return
		}
		if msg.Data[0] != WebRTCFrameMagic0 || msg.Data[1] != WebRTCFrameMagic1 {
			return
		}
		frameID := binary.BigEndian.Uint32(msg.Data[2:6])
		chunkIdx := int(binary.BigEndian.Uint16(msg.Data[6:8]))
		chunkCount := int(binary.BigEndian.Uint16(msg.Data[8:10]))
		flags := binary.BigEndian.Uint16(msg.Data[10:12])
		if flags != 0 || chunkCount == 0 || chunkIdx >= chunkCount {
			return
		}
		acc, ok := frames[frameID]
		if !ok {
			acc = &chunkAccumulator{total: chunkCount, parts: make(map[int][]byte, chunkCount)}
			frames[frameID] = acc
		}
		chunkCopy := make([]byte, len(msg.Data)-WebRTCFrameHeaderSize)
		copy(chunkCopy, msg.Data[WebRTCFrameHeaderSize:])
		acc.parts[chunkIdx] = chunkCopy
		if len(acc.parts) == acc.total {
			var buf bytes.Buffer
			for i := 0; i < acc.total; i++ {
				buf.Write(acc.parts[i])
			}
			select {
			case reassembledCh <- buf.Bytes():
			default:
			}
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := mgr.HandleOffer(ctx, offerReq)
	if err != nil {
		t.Fatalf("HandleOffer: %v", err)
	}
	if resp.Type != "answer" || resp.SDP == "" {
		t.Fatalf("unexpected answer response: %+v", resp)
	}
	if len(resp.SessionID) != 16 {
		t.Fatalf("expected 16-hex sessionId, got %q", resp.SessionID)
	}
	if resp.Transport != WebRTCTransportName || resp.Channel != WebRTCDataChannelLabel {
		t.Fatalf("unexpected transport/channel: %+v", resp)
	}
	if resp.ICEServers == nil || len(resp.ICEServers) != 0 {
		t.Fatalf("expected non-nil empty iceServers, got %#v", resp.ICEServers)
	}
	if mgr.ActiveCount() != 1 {
		t.Fatalf("expected ActiveCount=1, got %d", mgr.ActiveCount())
	}

	if err := clientPC.SetRemoteDescription(webrtc.SessionDescription{
		Type: webrtc.SDPTypeAnswer,
		SDP:  resp.SDP,
	}); err != nil {
		t.Fatalf("client SetRemoteDescription: %v", err)
	}

	select {
	case got := <-reassembledCh:
		if !bytes.Equal(got, payload) {
			t.Fatalf("reassembled frame mismatch: got %d bytes, want %d", len(got), len(payload))
		}
	case <-time.After(8 * time.Second):
		t.Fatalf("timed out waiting for reassembled JPEG frame over WebRTC DataChannel")
	}

	calls, w, q := mock.snapshotCalls()
	if calls == 0 || w != 1920 || q != 95 {
		t.Fatalf("expected clamped capture parameters (w=1920, q=95), got calls=%d w=%d q=%d", calls, w, q)
	}
}

func TestWebRTCManager_CaptureErrorNotification(t *testing.T) {
	t.Parallel()

	mock := &recordingMirror{err: errors.New("display offline")}
	mgr := NewWebRTCManager(mock, nil)
	defer func() {
		_ = mgr.Close()
	}()

	clientPC, clientDC, offerReq := createClientLoopbackPeer(t, true)
	offerReq.FPS = 15

	errMsgCh := make(chan string, 2)
	clientDC.OnMessage(func(msg webrtc.DataChannelMessage) {
		if msg.IsString {
			select {
			case errMsgCh <- string(msg.Data):
			default:
			}
		}
	})

	resp, err := mgr.HandleOffer(context.Background(), offerReq)
	if err != nil {
		t.Fatalf("HandleOffer: %v", err)
	}
	if err := clientPC.SetRemoteDescription(webrtc.SessionDescription{
		Type: webrtc.SDPTypeAnswer,
		SDP:  resp.SDP,
	}); err != nil {
		t.Fatalf("client SetRemoteDescription: %v", err)
	}

	select {
	case raw := <-errMsgCh:
		var parsed struct {
			Type  string `json:"type"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			t.Fatalf("invalid mirror.error json %q: %v", raw, err)
		}
		if parsed.Type != "mirror.error" || parsed.Error != "display offline" {
			t.Fatalf("unexpected mirror.error payload: %+v", parsed)
		}
	case <-time.After(8 * time.Second):
		t.Fatalf("timed out waiting for mirror.error JSON on DataChannel")
	}
}

func TestWebRTCManager_CapacityReapingAndClose(t *testing.T) {
	t.Parallel()

	mock := &recordingMirror{data: []byte{0xFF, 0xD8, 0xFF, 0xD9}}
	mgr := NewWebRTCManager(mock, nil)

	var pcs []*webrtc.PeerConnection
	for i := 0; i < DefaultMaxWebRTCPeers; i++ {
		clientPC, _, offerReq := createClientLoopbackPeer(t, true)
		resp, err := mgr.HandleOffer(context.Background(), offerReq)
		if err != nil {
			t.Fatalf("offer %d failed: %v", i, err)
		}
		if err := clientPC.SetRemoteDescription(webrtc.SessionDescription{
			Type: webrtc.SDPTypeAnswer,
			SDP:  resp.SDP,
		}); err != nil {
			t.Fatalf("SetRemoteDescription %d failed: %v", i, err)
		}
		pcs = append(pcs, clientPC)
	}

	if mgr.ActiveCount() != DefaultMaxWebRTCPeers {
		t.Fatalf("expected ActiveCount=%d, got %d", DefaultMaxWebRTCPeers, mgr.ActiveCount())
	}

	// 5th offer must fail with ErrWebRTCCapacity.
	_, _, extraOffer := createClientLoopbackPeer(t, true)
	if _, err := mgr.HandleOffer(context.Background(), extraOffer); !errors.Is(err, ErrWebRTCCapacity) {
		t.Fatalf("expected ErrWebRTCCapacity, got %v", err)
	}

	// Close one client peer and wait for reaping to free a slot.
	_ = pcs[0].Close()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.ActiveCount() < DefaultMaxWebRTCPeers {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if mgr.ActiveCount() >= DefaultMaxWebRTCPeers {
		t.Fatalf("expected closed peer to be reaped, ActiveCount=%d", mgr.ActiveCount())
	}

	// Replacement offer should now succeed.
	replPC, _, replOffer := createClientLoopbackPeer(t, true)
	var opened atomic.Bool
	resp, err := mgr.HandleOffer(context.Background(), replOffer)
	if err != nil {
		t.Fatalf("replacement offer failed: %v", err)
	}
	replPC.OnDataChannel(func(dc *webrtc.DataChannel) {
		opened.Store(true)
	})
	_ = replPC.SetRemoteDescription(webrtc.SessionDescription{
		Type: webrtc.SDPTypeAnswer,
		SDP:  resp.SDP,
	})
	_ = opened.Load()

	if err := mgr.Close(); err != nil {
		t.Fatalf("mgr.Close: %v", err)
	}
	if mgr.ActiveCount() != 0 {
		t.Fatalf("expected ActiveCount=0 after Close(), got %d", mgr.ActiveCount())
	}
	// Idempotent Close() and closed rejection.
	if err := mgr.Close(); err != nil {
		t.Fatalf("second mgr.Close: %v", err)
	}
	if _, err := mgr.HandleOffer(context.Background(), extraOffer); !errors.Is(err, ErrWebRTCClosed) {
		t.Fatalf("expected ErrWebRTCClosed after Close(), got %v", err)
	}
}

func createCandidateLessOffer(t *testing.T) WebRTCOfferRequest {
	t.Helper()
	api := webrtc.NewAPI()
	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: nil})
	if err != nil {
		t.Fatalf("client NewPeerConnection: %v", err)
	}
	defer func() { _ = pc.Close() }()

	if _, err := pc.CreateDataChannel(WebRTCDataChannelLabel, nil); err != nil {
		t.Fatalf("client CreateDataChannel: %v", err)
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatalf("client CreateOffer: %v", err)
	}
	return WebRTCOfferRequest{
		Type: "offer",
		SDP:  offer.SDP,
	}
}

func TestWebRTCManager_AbandonedOffersReapedAfterHandshakeTimeout(t *testing.T) {
	t.Parallel()

	payload := []byte{0xFF, 0xD8, 0x01, 0x02, 0xFF, 0xD9}
	mock := &recordingMirror{data: payload}

	defaultMgr := NewWebRTCManager(mock, nil)
	if defaultMgr.handshakeTimeout != DefaultWebRTCHandshakeTimeout {
		_ = defaultMgr.Close()
		t.Fatalf("expected default handshake timeout %v, got %v", DefaultWebRTCHandshakeTimeout, defaultMgr.handshakeTimeout)
	}
	if err := defaultMgr.Close(); err != nil {
		t.Fatalf("defaultMgr.Close: %v", err)
	}

	const testHandshakeTimeout = 150 * time.Millisecond
	mgr := NewWebRTCManagerWithConfig(mock, nil, WebRTCManagerConfig{
		HandshakeTimeout: testHandshakeTimeout,
	})
	defer func() {
		if err := mgr.Close(); err != nil {
			t.Fatalf("mgr.Close: %v", err)
		}
		if mgr.ActiveCount() != 0 {
			t.Fatalf("expected ActiveCount=0 after Close(), got %d", mgr.ActiveCount())
		}
	}()

	// Pre-create candidate-less offers so submitting 4 offers completes well before HandshakeTimeout.
	offers := make([]WebRTCOfferRequest, DefaultMaxWebRTCPeers+1)
	for i := range offers {
		offers[i] = createCandidateLessOffer(t)
	}

	for i := 0; i < DefaultMaxWebRTCPeers; i++ {
		resp, err := mgr.HandleOffer(context.Background(), offers[i])
		if err != nil {
			t.Fatalf("abandoned offer %d failed: %v", i, err)
		}
		if resp.SessionID == "" {
			t.Fatalf("expected non-empty sessionId for offer %d", i)
		}
	}

	if got := mgr.ActiveCount(); got != DefaultMaxWebRTCPeers {
		t.Fatalf("expected ActiveCount=%d before timeout, got %d", DefaultMaxWebRTCPeers, got)
	}

	// 5th offer must fail with ErrWebRTCCapacity while slots are occupied.
	if _, err := mgr.HandleOffer(context.Background(), offers[DefaultMaxWebRTCPeers]); !errors.Is(err, ErrWebRTCCapacity) {
		t.Fatalf("expected ErrWebRTCCapacity, got %v", err)
	}

	// Abandoned sessions must be automatically reaped after HandshakeTimeout.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.ActiveCount() == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got := mgr.ActiveCount(); got != 0 {
		t.Fatalf("expected all abandoned sessions to be reaped after %v, ActiveCount=%d", testHandshakeTimeout, got)
	}

	// Subsequent offer that completes handshake must succeed and remain alive past HandshakeTimeout.
	clientPC, clientDC, loopbackOffer := createClientLoopbackPeer(t, true)
	loopbackOffer.FPS = 15
	gotFrame := make(chan []byte, 2)
	clientDC.OnMessage(func(msg webrtc.DataChannelMessage) {
		if !msg.IsString && len(msg.Data) > WebRTCFrameHeaderSize {
			cp := make([]byte, len(msg.Data)-WebRTCFrameHeaderSize)
			copy(cp, msg.Data[WebRTCFrameHeaderSize:])
			select {
			case gotFrame <- cp:
			default:
			}
		}
	})

	resp, err := mgr.HandleOffer(context.Background(), loopbackOffer)
	if err != nil {
		t.Fatalf("subsequent HandleOffer failed after reap: %v", err)
	}
	if err := clientPC.SetRemoteDescription(webrtc.SessionDescription{
		Type: webrtc.SDPTypeAnswer,
		SDP:  resp.SDP,
	}); err != nil {
		t.Fatalf("client SetRemoteDescription: %v", err)
	}

	select {
	case got := <-gotFrame:
		if !bytes.Equal(got, payload) {
			t.Fatalf("streamed payload mismatch: got %x, want %x", got, payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for streamed frame after reap")
	}

	// Verify the handshake timer was cancelled on connect/open and does not reap active peers.
	time.Sleep(testHandshakeTimeout + 100*time.Millisecond)
	if got := mgr.ActiveCount(); got != 1 {
		t.Fatalf("expected connected peer to remain active past handshake timeout, ActiveCount=%d", got)
	}
}

func TestWebRTCManager_HandshakeTimeoutCloseRace(t *testing.T) {
	t.Parallel()

	mock := &recordingMirror{data: []byte{0xFF, 0xD8, 0xFF, 0xD9}}
	offer := createCandidateLessOffer(t)

	for i := 0; i < 12; i++ {
		mgr := NewWebRTCManagerWithConfig(mock, nil, WebRTCManagerConfig{
			HandshakeTimeout: 25 * time.Millisecond,
		})
		for j := 0; j < 2; j++ {
			if _, err := mgr.HandleOffer(context.Background(), offer); err != nil {
				_ = mgr.Close()
				t.Fatalf("iteration %d offer %d: %v", i, j, err)
			}
		}

		// Race Close() near the 25ms handshake timeout boundary.
		time.Sleep(time.Duration(18+(i%12)) * time.Millisecond)
		if err := mgr.Close(); err != nil {
			t.Fatalf("iteration %d Close(): %v", i, err)
		}
		if got := mgr.ActiveCount(); got != 0 {
			t.Fatalf("iteration %d expected ActiveCount=0 after Close(), got %d", i, got)
		}
	}
}

func TestWebRTCManager_InvalidSDPAndNilProvider(t *testing.T) {
	t.Parallel()

	nilMgr := NewWebRTCManager(nil, nil)
	defer func() { _ = nilMgr.Close() }()
	if _, err := nilMgr.HandleOffer(context.Background(), WebRTCOfferRequest{SDP: "v=0\r\n"}); !errors.Is(err, ErrWebRTCMirrorUnavailable) {
		t.Fatalf("expected ErrWebRTCMirrorUnavailable, got %v", err)
	}

	mgr := NewWebRTCManager(&recordingMirror{data: []byte{1, 2, 3}}, nil)
	defer func() { _ = mgr.Close() }()
	_, err := mgr.HandleOffer(context.Background(), WebRTCOfferRequest{
		Type: "offer",
		SDP:  "not-valid-sdp",
	})
	var valErr *WebRTCValidationError
	if !errors.As(err, &valErr) {
		t.Fatalf("expected WebRTCValidationError on invalid SDP, got %v", err)
	}
	if mgr.ActiveCount() != 0 {
		t.Fatalf("expected ActiveCount=0 after failed offer, got %d", mgr.ActiveCount())
	}
}

func TestWebRTCManager_DataChannelFallback(t *testing.T) {
	t.Parallel()

	payload := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x01, 0x02, 0xFF, 0xD9}
	mock := &recordingMirror{data: payload}
	mgr := NewWebRTCManager(mock, nil)
	defer func() {
		if err := mgr.Close(); err != nil {
			t.Fatalf("mgr.Close: %v", err)
		}
	}()

	// Client creates an unrelated DataChannel so SCTP is negotiated in the SDP,
	// forcing the server to fall back to creating "cyberdeck-mirror" itself.
	se := webrtc.SettingEngine{}
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeTCP4})
	se.SetIncludeLoopbackCandidate(true)
	se.SetInterfaceFilter(func(name string) bool {
		return name == "lo" || name == "lo0" || InterfaceFilter(name)
	})
	api := webrtc.NewAPI(webrtc.WithSettingEngine(se))
	clientPC, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: nil})
	if err != nil {
		t.Fatalf("client NewPeerConnection: %v", err)
	}
	defer func() { _ = clientPC.Close() }()

	if _, err := clientPC.CreateDataChannel("control", nil); err != nil {
		t.Fatalf("CreateDataChannel: %v", err)
	}

	gotFrame := make(chan []byte, 2)
	clientPC.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() != WebRTCDataChannelLabel {
			return
		}
		dc.OnMessage(func(msg webrtc.DataChannelMessage) {
			if !msg.IsString && len(msg.Data) > WebRTCFrameHeaderSize {
				cp := make([]byte, len(msg.Data)-WebRTCFrameHeaderSize)
				copy(cp, msg.Data[WebRTCFrameHeaderSize:])
				select {
				case gotFrame <- cp:
				default:
				}
			}
		})
	})

	offer, err := clientPC.CreateOffer(nil)
	if err != nil {
		t.Fatalf("CreateOffer: %v", err)
	}
	gatherDone := webrtc.GatheringCompletePromise(clientPC)
	if err := clientPC.SetLocalDescription(offer); err != nil {
		t.Fatalf("SetLocalDescription: %v", err)
	}
	select {
	case <-gatherDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("client gather timeout")
	}

	resp, err := mgr.HandleOffer(context.Background(), WebRTCOfferRequest{
		Type: "offer",
		SDP:  clientPC.LocalDescription().SDP,
		FPS:  15,
	})
	if err != nil {
		t.Fatalf("HandleOffer: %v", err)
	}
	if err := clientPC.SetRemoteDescription(webrtc.SessionDescription{
		Type: webrtc.SDPTypeAnswer,
		SDP:  resp.SDP,
	}); err != nil {
		t.Fatalf("SetRemoteDescription: %v", err)
	}

	select {
	case got := <-gotFrame:
		if !bytes.Equal(got, payload) {
			t.Fatalf("fallback frame mismatch: got %x, want %x", got, payload)
		}
	case <-time.After(8 * time.Second):
		t.Fatalf("timed out waiting for fallback DataChannel frame")
	}
}
