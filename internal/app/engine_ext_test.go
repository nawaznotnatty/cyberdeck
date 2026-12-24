package app

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/store"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
	"github.com/nawaznotnatty/cyberdeck/internal/transport"
)

type fakeAudioWithPeak struct {
	mu     sync.Mutex
	muted  bool
	vol    float64
	peak   float64
	peakUp bool
}

func (f *fakeAudioWithPeak) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "fake-peak"}
}
func (f *fakeAudioWithPeak) State(_ context.Context) (providers.AudioState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return providers.AudioState{MasterVolume: f.vol, MasterMuted: f.muted}, nil
}
func (f *fakeAudioWithPeak) SetMasterVolume(_ context.Context, vol float64) error {
	f.mu.Lock()
	f.vol = vol
	f.mu.Unlock()
	return nil
}
func (f *fakeAudioWithPeak) SetMasterMute(_ context.Context, muted bool) error {
	f.mu.Lock()
	f.muted = muted
	f.mu.Unlock()
	return nil
}
func (f *fakeAudioWithPeak) SetAppVolume(_ context.Context, _ string, _ float64) error { return nil }
func (f *fakeAudioWithPeak) SetAppMute(_ context.Context, _ string, _ bool) error      { return nil }
func (f *fakeAudioWithPeak) OutputPeak(_ context.Context) (providers.AudioPeak, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.peakUp {
		f.peak = 0.72
	}
	return providers.AudioPeak{Peak: f.peak, RMS: f.peak * 0.6, Available: true, Source: "fake-monitor", UpdatedAt: time.Now().UTC()}, nil
}

type fakeInputRec struct {
	mu     sync.Mutex
	events []providers.InputEvent
}

func (f *fakeInputRec) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "fake-input"}
}
func (f *fakeInputRec) Inject(_ context.Context, ev providers.InputEvent) error {
	f.mu.Lock()
	f.events = append(f.events, ev)
	f.mu.Unlock()
	return nil
}
func (f *fakeInputRec) Events() []providers.InputEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]providers.InputEvent(nil), f.events...)
}

type fakeWindowRec struct {
	mu      sync.Mutex
	focused string
	closed  int
	ws      string
}

func (f *fakeWindowRec) Capability() providers.CapabilityInfo {
	return providers.CapabilityInfo{Available: true, Backend: "fake-win"}
}
func (f *fakeWindowRec) ActiveWindow(_ context.Context) (providers.WindowInfo, error) {
	return providers.WindowInfo{}, nil
}
func (f *fakeWindowRec) Watch(ctx context.Context, _ chan<- providers.WindowEvent) error {
	<-ctx.Done()
	return nil
}
func (f *fakeWindowRec) FocusWindow(_ context.Context, appID string) error {
	f.mu.Lock()
	f.focused = appID
	f.mu.Unlock()
	return nil
}
func (f *fakeWindowRec) CloseActive(_ context.Context) error {
	f.mu.Lock()
	f.closed++
	f.mu.Unlock()
	return nil
}
func (f *fakeWindowRec) SwitchWorkspace(_ context.Context, target string) error {
	f.mu.Lock()
	f.ws = target
	f.mu.Unlock()
	return nil
}

func TestFocusPomodoroNotificationBatchingAndApprovalBypass(t *testing.T) {
	t.Parallel()
	st, err := store.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	hub := transport.NewHub(128)
	eng := NewEngine(st, nil, hub, providers.Bundle{}, nil)

	if _, err := eng.SetFocusAction(context.Background(), "toggle_batch", nil); err != nil {
		t.Fatalf("toggle_batch: %v", err)
	}
	fs, err := eng.SetFocusAction(context.Background(), "start", map[string]any{"workSec": 60, "breakSec": 10})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if fs.Mode != "work" || !fs.BatchLowPriority {
		t.Fatalf("unexpected focus state: %+v", fs)
	}

	seq, _ := hub.PollSince(context.Background(), 0, domain.AllScopes(), 0)

	// Send 35 low-priority notifications; cap at 32 and none emitted yet.
	for i := 0; i < 35; i++ {
		eng.SendNotification("Build", fmt.Sprintf("info-%d", i), "info")
	}
	if got := eng.BufferedNotificationCount(); got != 32 {
		t.Fatalf("expected buffered cap 32, got %d", got)
	}
	seq, evs := hub.PollSince(context.Background(), seq, domain.AllScopes(), 0)
	for _, ev := range evs {
		if ev.Type == "notify" {
			t.Fatalf("low-priority notification leaked during work batching: %+v", ev)
		}
	}

	// Alert notification MUST bypass batching immediately.
	eng.SendNotification("Critical", "Disk full", "alert")
	seq, evs = hub.PollSince(context.Background(), seq, domain.AllScopes(), 0)
	sawAlert := false
	for _, ev := range evs {
		if ev.Type == "notify" {
			sawAlert = true
		}
	}
	if !sawAlert {
		t.Fatal("expected alert notification to bypass focus batching")
	}

	// RequestApproval MUST bypass batching immediately.
	done := make(chan domain.ApprovalPrompt, 1)
	go func() {
		ap, _ := eng.RequestApproval(context.Background(), "Deploy prod?", "confirm", "mcp", 2*time.Second)
		done <- ap
	}()
	deadline := time.Now().Add(time.Second)
	var pendingID string
	for time.Now().Before(deadline) {
		for _, a := range eng.ListApprovals() {
			if a.Status == "pending" {
				pendingID = a.ID
			}
		}
		if pendingID != "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if pendingID == "" {
		t.Fatal("expected approval prompt to be emitted immediately during focus batching")
	}
	_, _ = eng.RespondApproval(pendingID, "dev-owner", true, "ok")
	<-done
	seq, _ = hub.PollSince(context.Background(), seq, domain.AllScopes(), 0)

	// Transitioning out of work (reset -> idle) MUST flush all 32 buffered notifications.
	fs, err = eng.SetFocusAction(context.Background(), "reset", nil)
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	if fs.Mode != "idle" || fs.BufferedCount != 0 {
		t.Fatalf("expected idle & bufferedCount=0 after reset, got %+v", fs)
	}
	_, evs = hub.PollSince(context.Background(), seq, domain.AllScopes(), 0)
	flushedCount := 0
	for _, ev := range evs {
		if ev.Type == "notify" {
			flushedCount++
		}
	}
	if flushedCount != 32 {
		t.Fatalf("expected 32 flushed notify events, got %d", flushedCount)
	}

	// Call mode / end meeting updates TallyState.OnCall.
	fs, err = eng.SetFocusAction(context.Background(), "call_mode", nil)
	if err != nil || !fs.InMeeting || !eng.Tally().OnCall {
		t.Fatalf("expected inMeeting & onCall true, got focus=%+v tally=%+v err=%v", fs, eng.Tally(), err)
	}
	fs, err = eng.SetFocusAction(context.Background(), "end_meeting", nil)
	if err != nil || fs.InMeeting || eng.Tally().OnCall {
		t.Fatalf("expected inMeeting & onCall false, got focus=%+v tally=%+v err=%v", fs, eng.Tally(), err)
	}
}

func TestAudioPeakSamplerAndTallyRecompute(t *testing.T) {
	t.Parallel()
	st, err := store.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	hub := transport.NewHub(32)
	aud := &fakeAudioWithPeak{vol: 0.5, peak: 0.25}
	eng := NewEngine(st, nil, hub, providers.Bundle{Audio: aud}, nil)

	// Register an active client so hub.Count() > 0.
	_, cancelSess := context.WithCancel(context.Background())
	defer cancelSess()
	hub.Register("sess-1", "dev-1", "ws", domain.AllScopes(), cancelSess)
	defer hub.Unregister("sess-1")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		eng.StartAudioPeakSampler(ctx)
	}()

	deadline := time.Now().Add(2 * time.Second)
	var seq uint64
	gotPeak := false
	for time.Now().Before(deadline) {
		var evs []transport.Envelope
		seq, evs = hub.PollSince(context.Background(), seq, []domain.Scope{domain.ScopeTelemetryRead}, 0)
		for _, ev := range evs {
			if ev.Type == "audio.peak" {
				gotPeak = true
			}
		}
		if gotPeak {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	cancel()
	<-done
	if !gotPeak {
		t.Fatal("expected audio.peak event from 150ms sampler")
	}
	if eng.AudioPeak().Peak < 0.2 {
		t.Fatalf("expected cached audioPeak ~0.25, got %+v", eng.AudioPeak())
	}
}

func TestCalendarICSCalDAVAndMeetingWarning(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := store.New(dir, 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	esc, _, _, err := store.OpenSecretEscrow(dir)
	if err != nil {
		t.Fatalf("OpenSecretEscrow: %v", err)
	}
	if err := esc.SetSecret("caldav_password", "secret-cal-pw"); err != nil {
		t.Fatalf("SetSecret: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	icsPath := filepath.Join(dir, "work.ics")
	icsContent := fmt.Sprintf("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:ics-soon\r\nSUMMARY:Standup\r\nDTSTART:%s\r\nDTEND:%s\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n",
		now.Add(60*time.Second).Format("20060102T150405Z"),
		now.Add(30*time.Minute).Format("20060102T150405Z"),
	)
	if err := os.WriteFile(icsPath, []byte(icsContent), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	var gotUser, gotPass string
	davSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, _ = r.BasicAuth()
		activeICS := fmt.Sprintf("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:dav-live\r\nSUMMARY:Design Review\r\nDTSTART:%s\r\nDTEND:%s\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n",
			now.Add(-5*time.Minute).Format("20060102T150405Z"),
			now.Add(25*time.Minute).Format("20060102T150405Z"),
		)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(activeICS))
	}))
	defer davSrv.Close()

	// 1. Test 2-minute upcoming meeting warning from .ics only.
	if _, err := st.UpdateDeck(func(d *domain.Deck) error {
		d.Calendar = &domain.CalendarConfig{
			ICSPaths: []string{icsPath},
			PollSec:  60,
		}
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck ics: %v", err)
	}
	hub := transport.NewHub(64)
	eng := NewEngine(st, nil, hub, providers.Bundle{}, nil)
	eng.SetEscrow(esc)

	if err := eng.RefreshCalendar(context.Background(), now); err != nil {
		t.Fatalf("RefreshCalendar ics: %v", err)
	}
	next, inMeet, _ := eng.NextCalendarState()
	if inMeet || next == nil || next.UID != "ics-soon" {
		t.Fatalf("expected upcoming ics-soon and inMeet=false, got next=%+v inMeet=%v", next, inMeet)
	}
	_, evs := hub.PollSince(context.Background(), 0, domain.AllScopes(), 0)
	sawWarn := false
	for _, ev := range evs {
		if ev.Type == "notify" {
			sawWarn = true
		}
	}
	if !sawWarn {
		t.Fatal("expected 2-minute upcoming meeting warning notification")
	}

	// 2. Test CalDAV REPORT with escrowed password and active meeting auto-flip.
	if _, err := st.UpdateDeck(func(d *domain.Deck) error {
		d.Calendar = &domain.CalendarConfig{
			ICSPaths:   []string{icsPath},
			CalDAVURL:  davSrv.URL,
			CalDAVUser: "alice",
			PollSec:    60,
		}
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck caldav: %v", err)
	}
	if err := eng.RefreshCalendar(context.Background(), now); err != nil {
		t.Fatalf("RefreshCalendar caldav: %v", err)
	}
	if gotUser != "alice" || gotPass != "secret-cal-pw" {
		t.Fatalf("unexpected CalDAV basic auth: user=%q pass=%q", gotUser, gotPass)
	}
	next, inMeet, _ = eng.NextCalendarState()
	if !inMeet || next == nil || next.UID != "dav-live" {
		t.Fatalf("expected active dav-live and inMeet=true, got next=%+v inMeet=%v", next, inMeet)
	}
}

func TestOBSAndMQTTLifecycleAndCommands(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := store.New(dir, 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	esc, _, _, err := store.OpenSecretEscrow(dir)
	if err != nil {
		t.Fatalf("OpenSecretEscrow: %v", err)
	}
	_ = esc.SetSecret("obs_password", "obs-secret")
	_ = esc.SetSecret("mqtt_password", "mq-secret")

	// Mock OBS WebSocket v5 server.
	obsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "bye")
		ctx := r.Context()

		salt := "somesalt"
		challenge := "somechal"
		_ = conn.Write(ctx, websocket.MessageText, []byte(fmt.Sprintf(`{"op":0,"d":{"obsWebSocketVersion":"5.3.0","rpcVersion":1,"authentication":{"challenge":%q,"salt":%q}}}`, challenge, salt)))

		_, rawID, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var identEnv struct {
			Op int `json:"op"`
			D  struct {
				Authentication string `json:"authentication"`
			} `json:"d"`
		}
		_ = json.Unmarshal(rawID, &identEnv)
		h1 := sha256.Sum256([]byte("obs-secret" + salt))
		h2 := sha256.Sum256([]byte(base64.StdEncoding.EncodeToString(h1[:]) + challenge))
		wantAuth := base64.StdEncoding.EncodeToString(h2[:])
		if identEnv.D.Authentication != wantAuth {
			return
		}
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":2,"d":{"negotiatedRpcVersion":1}}`))

		for {
			_, msg, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var reqEnv struct {
				Op int `json:"op"`
				D  struct {
					RequestType string `json:"requestType"`
					RequestID   string `json:"requestId"`
				} `json:"d"`
			}
			if json.Unmarshal(msg, &reqEnv) != nil {
				continue
			}
			respData := map[string]any{}
			if reqEnv.D.RequestType == "ToggleStream" {
				respData["outputActive"] = true
			}
			resp, _ := json.Marshal(map[string]any{
				"op": 7,
				"d": map[string]any{
					"requestType":   reqEnv.D.RequestType,
					"requestId":     reqEnv.D.RequestID,
					"requestStatus": map[string]any{"result": true, "code": 100},
					"responseData":  respData,
				},
			})
			_ = conn.Write(ctx, websocket.MessageText, resp)
		}
	}))
	defer obsSrv.Close()
	obsWSURL := "ws" + strings.TrimPrefix(obsSrv.URL, "http")

	// Mock TCP MQTT v3.1.1 broker.
	mqLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("mqtt listen: %v", err)
	}
	defer mqLn.Close()
	publishedCh := make(chan string, 4)
	go func() {
		for {
			c, err := mqLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				for {
					hdr, err := br.ReadByte()
					if err != nil {
						return
					}
					remLen := 0
					mult := 1
					for i := 0; i < 4; i++ {
						b, err := br.ReadByte()
						if err != nil {
							return
						}
						remLen += int(b&127) * mult
						if b&128 == 0 {
							break
						}
						mult *= 128
					}
					payload := make([]byte, remLen)
					if _, err := io.ReadFull(br, payload); err != nil {
						return
					}
					switch hdr >> 4 {
					case 1: // CONNECT
						_, _ = conn.Write([]byte{0x20, 0x02, 0x00, 0x00})
					case 3: // PUBLISH
						tLen := int(binary.BigEndian.Uint16(payload[:2]))
						topic := string(payload[2 : 2+tLen])
						qos := (hdr >> 1) & 0x03
						off := 2 + tLen
						if qos > 0 {
							pktID := binary.BigEndian.Uint16(payload[off : off+2])
							off += 2
							_, _ = conn.Write([]byte{0x40, 0x02, byte(pktID >> 8), byte(pktID)})
						}
						publishedCh <- topic + "=" + string(payload[off:])
					case 12: // PINGREQ
						_, _ = conn.Write([]byte{0xD0, 0x00})
					case 14: // DISCONNECT
						return
					}
				}
			}(c)
		}
	}()

	if _, err := st.UpdateDeck(func(d *domain.Deck) error {
		d.Integrations = &domain.IntegrationConfig{
			OBS: &domain.OBSConfig{Enabled: true, URL: obsWSURL, AutoReconnect: true},
			MQTT: &domain.MQTTConfig{
				Enabled:  true,
				Broker:   mqLn.Addr().String(),
				ClientID: "cyberdeck-test",
				Scenes: []domain.MQTTScene{
					{ID: "studio_on", Label: "Studio", Topic: "desk/lights", Payload: "ON", QoS: 1},
				},
			},
		}
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck integrations: %v", err)
	}

	hub := transport.NewHub(64)
	eng := NewEngine(st, nil, hub, providers.Bundle{}, nil)
	eng.SetEscrow(esc)
	eng.SyncIntegrations(context.Background())
	defer eng.Close()

	macrosDev := transport.DeviceContext{
		Device: domain.PairedDevice{ID: "dev-1"},
		Scopes: []domain.Scope{domain.ScopeMacrosExec, domain.ScopeHUDView},
	}

	resOBS, code, err := eng.HandleCommand(context.Background(), macrosDev, transport.CommandRequest{
		Action: "obs.cmd",
		Target: "stream.toggle",
	})
	if err != nil || code != http.StatusOK {
		t.Fatalf("obs.cmd failed: %d %v", code, err)
	}
	obsSnap, ok := resOBS.(OBSStateSnapshot)
	if !ok || !obsSnap.Connected || !obsSnap.Streaming {
		t.Fatalf("expected connected & streaming OBSStateSnapshot, got %+v", resOBS)
	}
	if !eng.Tally().OnAir {
		t.Fatal("expected Tally.OnAir=true when OBS is streaming")
	}

	resMQ, code, err := eng.HandleCommand(context.Background(), macrosDev, transport.CommandRequest{
		Action: "mqtt.scene",
		Target: "studio_on",
	})
	if err != nil || code != http.StatusOK {
		t.Fatalf("mqtt.scene failed: %d %v", code, err)
	}
	mqSnap, ok := resMQ.(MQTTStateSnapshot)
	if !ok || !mqSnap.Connected || mqSnap.LastScene != "studio_on" {
		t.Fatalf("expected connected MQTTStateSnapshot with lastScene=studio_on, got %+v", resMQ)
	}
	select {
	case msg := <-publishedCh:
		if msg != "desk/lights=ON" {
			t.Fatalf("unexpected mqtt publish: %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for MQTT publish")
	}
}

func TestHandleCommandExtensionsStateSyncAndTriggers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := store.New(dir, 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	ms, err := store.OpenMetricStore(dir, 20)
	if err != nil {
		t.Fatalf("OpenMetricStore: %v", err)
	}
	defer ms.Close()
	esc, _, _, err := store.OpenSecretEscrow(dir)
	if err != nil {
		t.Fatalf("OpenSecretEscrow: %v", err)
	}
	_ = esc.SetSecret("fleet_cred_host-b", "token-b")

	// Prepare temp git repo for allowlisted git_status widget.
	repoDir := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	runGit := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", repoDir}, args...)...)
		if out, gErr := cmd.CombinedOutput(); gErr != nil {
			t.Fatalf("git %v failed: %v (%s)", args, gErr, string(out))
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")
	_ = os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hello\n"), 0o644)
	runGit("add", "README.md")
	runGit("commit", "-m", "init")

	// Start loopback UDP listener for WoL magic packet verification.
	udpConn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("udp listen: %v", err)
	}
	defer udpConn.Close()
	udpPort := udpConn.LocalAddr().(*net.UDPAddr).Port

	if _, err := st.UpdateDeck(func(d *domain.Deck) error {
		d.Snippets = []domain.SnippetDef{
			{ID: "greet", Title: "Greet", Body: "hello world"},
			{ID: "deploy", Title: "Deploy", Body: "make deploy", Shell: true},
		}
		d.FleetHosts = []domain.FleetHostRef{
			{ID: "host-b", Name: "Studio Box", Origin: "https://127.0.0.1:9443", CertFP: strings.Repeat("a", 64), TLS: true, MAC: "AA:BB:CC:DD:EE:FF", Broadcast: "127.0.0.1"},
		}
		d.Macros = append(d.Macros, domain.MacroDef{
			ID:    "glyph_macro",
			Label: "Glyph Pulse",
			Steps: []domain.MacroStep{{Kind: "glyph", Target: "glyph-1", Args: []string{"check"}}},
		})
		d.AllowlistedMCP = append(d.AllowlistedMCP, "glyph_macro")
		d.Collections = append(d.Collections, domain.TriggerCollection{
			ID: "col-ext", Name: "Ext", Enabled: true,
			Triggers: []domain.Trigger{
				{
					ID: "tr-ext", Enabled: true, Event: "on_mcp_event",
					Actions: []domain.TriggerStep{
						{Kind: "set_glyph", Target: "glyph-trig", Value: "heart"},
						{Kind: "set_beacon", Target: "beacon-trig", Value: map[string]any{"state": "pass", "command": "go test"}},
					},
				},
			},
		})
		d.Pages[0].Widgets = append(d.Pages[0].Widgets, domain.MultiSpanWidget{
			ID: "git-1", Type: "git_status", Title: "GIT", Col: 0, Row: 0, ColSpan: 2, RowSpan: 1,
			Config: map[string]any{"repoPath": repoDir},
		})
		return nil
	}); err != nil {
		t.Fatalf("UpdateDeck: %v", err)
	}

	inp := &fakeInputRec{}
	win := &fakeWindowRec{}
	hub := transport.NewHub(64)
	eng := NewEngine(st, ms, hub, providers.Bundle{Input: inp, Window: win}, nil)
	eng.SetEscrow(esc)

	armMgr := security.NewArmManager(30 * time.Second)
	eng.SetArmVerifier(armMgr.Consume)

	kbDev := transport.DeviceContext{
		Device: domain.PairedDevice{ID: "dev-kb"},
		Scopes: []domain.Scope{domain.ScopeInputKeyboard, domain.ScopeTelemetryRead, domain.ScopeMacrosExec, domain.ScopeHUDView},
	}
	adminDev := transport.DeviceContext{
		Device: domain.PairedDevice{ID: "dev-adm"},
		Scopes: domain.AllScopes(),
	}

	// Non-shell snippet succeeds with input:keyboard.
	if _, code, err := eng.HandleCommand(context.Background(), kbDev, transport.CommandRequest{
		Action: "snippet.exec",
		Target: "greet",
	}); err != nil || code != http.StatusOK {
		t.Fatalf("non-shell snippet.exec failed: %d %v", code, err)
	}

	// Missing snippet returns 404.
	if _, code, _ := eng.HandleCommand(context.Background(), kbDev, transport.CommandRequest{
		Action: "snippet.exec",
		Target: "missing",
	}); code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing snippet, got %d", code)
	}

	// Shell snippet without ops:admin or armToken returns 403.
	if _, code, _ := eng.HandleCommand(context.Background(), kbDev, transport.CommandRequest{
		Action: "snippet.exec",
		Target: "deploy",
	}); code != http.StatusForbidden {
		t.Fatalf("expected 403 for unarmed shell snippet, got %d", code)
	}

	tok, _, _ := armMgr.Arm("dev-adm", domain.ScopeOpsAdmin)
	if _, code, err := eng.HandleCommand(context.Background(), adminDev, transport.CommandRequest{
		Action:   "snippet.exec",
		Target:   "deploy",
		ArmToken: tok,
	}); err != nil || code != http.StatusOK {
		t.Fatalf("armed shell snippet failed: %d %v", code, err)
	}
	// Replay fails with 403.
	if _, code, _ := eng.HandleCommand(context.Background(), adminDev, transport.CommandRequest{
		Action:   "snippet.exec",
		Target:   "deploy",
		ArmToken: tok,
	}); code != http.StatusForbidden {
		t.Fatalf("expected 403 on armToken replay, got %d", code)
	}

	// Armed wol.wake sends 102-byte magic packet.
	wolTok, _, _ := armMgr.Arm("dev-adm", domain.ScopeOpsAdmin)
	if _, code, err := eng.HandleCommand(context.Background(), adminDev, transport.CommandRequest{
		Action:   "wol.wake",
		Target:   "host-b",
		ArmToken: wolTok,
		Params:   map[string]any{"port": float64(udpPort)},
	}); err != nil || code != http.StatusOK {
		t.Fatalf("wol.wake failed: %d %v", code, err)
	}
	buf := make([]byte, 256)
	_ = udpConn.SetReadDeadline(time.Now().Add(time.Second))
	n, _, err := udpConn.ReadFrom(buf)
	if err != nil || n != 102 {
		t.Fatalf("expected 102-byte WoL packet, got n=%d err=%v", n, err)
	}

	// safety.exec requires ARMED.
	if _, code, _ := eng.HandleCommand(context.Background(), adminDev, transport.CommandRequest{
		Action: "safety.exec",
		Target: "glyph_macro",
		Params: map[string]any{"kind": "macro"},
	}); code != http.StatusForbidden {
		t.Fatalf("expected 403 for unarmed safety.exec, got %d", code)
	}
	safeTok, _, _ := armMgr.Arm("dev-adm", domain.ScopeOpsAdmin)
	if _, code, err := eng.HandleCommand(context.Background(), adminDev, transport.CommandRequest{
		Action:   "safety.exec",
		Target:   "glyph_macro",
		ArmToken: safeTok,
		Params:   map[string]any{"kind": "macro"},
	}); err != nil || code != http.StatusOK {
		t.Fatalf("armed safety.exec failed: %d %v", code, err)
	}
	if _, ok := eng.Glyphs()["glyph-1"]; !ok {
		t.Fatal("expected macro glyph step to set glyph-1")
	}

	// window.cmd focus/workspace/cycle/close.
	for _, tc := range []struct {
		target string
		params map[string]any
	}{
		{"focus", map[string]any{"appId": "kitty"}},
		{"workspace", map[string]any{"workspace": "2"}},
		{"cycle", map[string]any{"direction": float64(1)}},
		{"close", nil},
	} {
		if _, code, err := eng.HandleCommand(context.Background(), kbDev, transport.CommandRequest{
			Action: "window.cmd",
			Target: tc.target,
			Params: tc.params,
		}); err != nil || code != http.StatusOK {
			t.Fatalf("window.cmd %s failed: %d %v", tc.target, code, err)
		}
	}

	// git.status resolves allowlisted widget repoPath and never uses arbitrary client paths.
	gitRes, code, err := eng.HandleCommand(context.Background(), kbDev, transport.CommandRequest{
		Action: "git.status",
		Params: map[string]any{"widgetId": "git-1", "path": "/etc"},
	})
	if err != nil || code != http.StatusOK {
		t.Fatalf("git.status failed: %d %v", code, err)
	}
	if !strings.Contains(fmt.Sprintf("%+v", gitRes), "Repo:repo") {
		t.Fatalf("expected allowlisted git repo, got %+v", gitRes)
	}

	// Trigger steps set_glyph and set_beacon.
	eng.FireEvent(context.Background(), "on_mcp_event", map[string]any{"tool": "test"})
	if _, ok := eng.Glyphs()["glyph-trig"]; !ok {
		t.Fatal("expected trigger set_glyph to populate glyph-trig")
	}
	if b, ok := eng.Beacons()["beacon-trig"]; !ok || b.State != "pass" {
		t.Fatalf("expected trigger set_beacon pass, got %+v", eng.Beacons())
	}

	// RecordAgentUsage called when TokensUsed > 0 or CostUSD > 0, reflected in StateSyncPayload.
	eng.SetTileStatusContext(context.Background(), domain.AgentTileStatus{
		TileID:     "a1",
		AgentName:  "Claude",
		Model:      "claude-sonnet",
		State:      "running",
		TokensUsed: 5000,
		CostUSD:    0.15,
	})
	syncPayload := eng.StateSyncPayload("dev-adm")
	for _, key := range []string{
		"agentTiles", "approvals", "hostState", "window", "notes", "feedbacks", "vars", "audioProfiles", "activeAudioProfile",
		"glyphs", "beacons", "tally", "focus", "audioPeak", "agentBudget", "obs", "mqtt", "fleetHosts",
	} {
		if _, ok := syncPayload[key]; !ok {
			t.Fatalf("StateSyncPayload missing key %q", key)
		}
	}
	budget, ok := syncPayload["agentBudget"].(domain.DailyAgentBudget)
	if !ok || budget.TotalTokens != 5000 {
		t.Fatalf("expected agentBudget totalTokens=5000, got %+v", syncPayload["agentBudget"])
	}
	fleetViews, ok := syncPayload["fleetHosts"].([]FleetHostView)
	if !ok || len(fleetViews) != 1 || !fleetViews[0].HasCredential {
		t.Fatalf("expected fleetHosts with hasCredential=true, got %+v", syncPayload["fleetHosts"])
	}
}

func TestRequestApprovalWithToolArgsCapAndHubBroadcast(t *testing.T) {
	t.Parallel()
	st, err := store.New(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	hub := transport.NewHub(32)
	eng := NewEngine(st, nil, hub, providers.Bundle{}, nil)

	resolvePending := func(wantTool string) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			for _, a := range eng.ListApprovals() {
				if a.Status == "pending" && a.ToolName == wantTool {
					_, _ = eng.RespondApproval(a.ID, "dev-owner", true, "ok")
					return
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Errorf("timed out waiting for pending approval %q", wantTool)
	}

	// 1. Normal ToolArgs preserved and broadcast on Hub approval.request.
	seq, _ := hub.PollSince(context.Background(), 0, domain.AllScopes(), 0)
	doneNormal := make(chan domain.ApprovalPrompt, 1)
	go func() {
		ap, reqErr := eng.RequestApprovalWithTool(
			context.Background(),
			"Run tests",
			"Execute unit suite",
			"mcp",
			"run_command",
			map[string]any{"cmd": "go test ./internal/...", "safe": true},
			2*time.Second,
		)
		if reqErr != nil {
			t.Errorf("RequestApprovalWithTool normal: %v", reqErr)
		}
		doneNormal <- ap
	}()
	resolvePending("run_command")
	apNormal := <-doneNormal
	if apNormal.ToolName != "run_command" {
		t.Fatalf("expected ToolName=run_command, got %q", apNormal.ToolName)
	}
	argsMap, ok := apNormal.ToolArgs.(map[string]any)
	if !ok || argsMap["cmd"] != "go test ./internal/..." {
		t.Fatalf("unexpected normal ToolArgs: %#v", apNormal.ToolArgs)
	}
	var evs []transport.Envelope
	seq, evs = hub.PollSince(context.Background(), seq, domain.AllScopes(), 0)
	sawNormalReq := false
	for _, ev := range evs {
		if ev.Type == "approval.request" {
			p, ok := ev.Payload.(domain.ApprovalPrompt)
			if ok && p.ID == apNormal.ID && p.ToolName == "run_command" {
				sawNormalReq = true
			}
		}
	}
	if !sawNormalReq {
		t.Fatalf("expected approval.request on Hub for normal ToolArgs, got %+v", evs)
	}

	// 2. Oversized (> 8 KiB) escape-heavy JSON ToolArgs must be capped to <= 8192 bytes with _truncated: true.
	escapeHeavy := strings.Repeat("\"\\\n\t<>&", 2500)
	doneBig := make(chan domain.ApprovalPrompt, 1)
	go func() {
		ap, reqErr := eng.RequestApprovalWithTool(
			context.Background(),
			"Write big file",
			"Large payload",
			"mcp",
			"write_file",
			map[string]any{"content": escapeHeavy},
			2*time.Second,
		)
		if reqErr != nil {
			t.Errorf("RequestApprovalWithTool oversized: %v", reqErr)
		}
		doneBig <- ap
	}()
	resolvePending("write_file")
	apBig := <-doneBig
	if apBig.ToolName != "write_file" {
		t.Fatalf("expected ToolName=write_file, got %q", apBig.ToolName)
	}
	rawCapped, err := json.Marshal(apBig.ToolArgs)
	if err != nil {
		t.Fatalf("marshal capped ToolArgs: %v", err)
	}
	if len(rawCapped) > 8192 {
		t.Fatalf("expected serialized ToolArgs <= 8192 bytes, got %d", len(rawCapped))
	}
	bigMap, ok := apBig.ToolArgs.(map[string]any)
	if !ok || bigMap["_truncated"] != true {
		t.Fatalf("expected _truncated: true in capped ToolArgs, got %#v", apBig.ToolArgs)
	}
	if orig, ok := bigMap["originalBytes"].(int); !ok || orig <= 8192 {
		t.Fatalf("expected originalBytes > 8192, got %#v", bigMap["originalBytes"])
	}

	_, evs = hub.PollSince(context.Background(), seq, domain.AllScopes(), 0)
	sawBigReq := false
	for _, ev := range evs {
		if ev.Type == "approval.request" {
			p, ok := ev.Payload.(domain.ApprovalPrompt)
			if ok && p.ID == apBig.ID {
				sawBigReq = true
				evBytes, _ := json.Marshal(p.ToolArgs)
				if len(evBytes) > 8192 {
					t.Fatalf("Hub approval.request ToolArgs exceeded 8192 bytes: %d", len(evBytes))
				}
			}
		}
	}
	if !sawBigReq {
		t.Fatalf("expected approval.request on Hub for oversized ToolArgs, got %+v", evs)
	}
}
