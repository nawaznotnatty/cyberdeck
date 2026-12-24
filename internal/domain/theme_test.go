package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/netip"
	"strings"
	"testing"
)

func minimalValidDeck() *Deck {
	return &Deck{
		Name:    "Test Deck",
		Columns: 6,
		Rows:    4,
		Pages: []Page{
			{
				ID:    "p1",
				Title: "Main",
				Widgets: []MultiSpanWidget{
					{ID: "w1", Type: "clock", Col: 0, Row: 0, ColSpan: 2, RowSpan: 1, Scope: ScopeHUDView},
				},
			},
		},
	}
}

func TestThemePackValidationAndParsing(t *testing.T) {
	t.Parallel()

	def := DefaultThemePack()
	if err := def.Validate(); err != nil {
		t.Fatalf("DefaultThemePack invalid: %v", err)
	}
	raw, err := json.Marshal(def)
	if err != nil {
		t.Fatalf("marshal default theme pack: %v", err)
	}
	parsed, err := ParseThemePack(raw)
	if err != nil {
		t.Fatalf("ParseThemePack(default): %v", err)
	}
	if parsed != def {
		t.Fatalf("ParseThemePack mismatch: got %+v, want %+v", parsed, def)
	}

	// Preset hex helper checks.
	for _, tc := range []struct {
		preset string
		hex    string
		ok     bool
	}{
		{"signal_red", "#D71921", true},
		{"braun_orange", "#FF5500", true},
		{"amber_crt", "#FFB000", true},
		{"phosphor_green", "#33FF66", true},
		{"pure_mono", "#F4F4F4", true},
		{"custom", "", false},
		{"unknown", "", false},
	} {
		got, ok := AccentPresetHex(tc.preset)
		if ok != tc.ok || got != tc.hex {
			t.Errorf("AccentPresetHex(%q) = (%q, %v), want (%q, %v)", tc.preset, got, ok, tc.hex, tc.ok)
		}
	}

	// Payload boundaries.
	if _, err := ParseThemePack(nil); err == nil {
		t.Fatal("expected empty payload error")
	}
	oversized := bytes.Repeat([]byte(" "), MaxThemePackBytes+1)
	if _, err := ParseThemePack(oversized); err == nil {
		t.Fatal("expected oversized payload (>32KiB) error")
	}
	if _, err := ParseThemePack([]byte("{not json")); err == nil {
		t.Fatal("expected malformed JSON error")
	}

	cases := []struct {
		name    string
		mutate  func(*ThemePack)
		wantErr bool
	}{
		{"valid custom", func(p *ThemePack) {
			p.BaseTheme = "braun"
			p.AccentPreset = "custom"
			p.AccentHex = "#12abCD"
			p.DotDensity = "dense"
			p.CornerRadiusScale = 0.0
			p.FontScale = 0.85
		}, false},
		{"valid upper bounds", func(p *ThemePack) {
			p.BaseTheme = "field"
			p.DotDensity = "sparse"
			p.CornerRadiusScale = 1.5
			p.FontScale = 1.25
		}, false},
		{"bad schemaVersion 0", func(p *ThemePack) { p.SchemaVersion = 0 }, true},
		{"bad schemaVersion 2", func(p *ThemePack) { p.SchemaVersion = 2 }, true},
		{"bad id uppercase", func(p *ThemePack) { p.ID = "Signal-Red" }, true},
		{"bad id empty", func(p *ThemePack) { p.ID = "" }, true},
		{"bad name empty", func(p *ThemePack) { p.Name = "   " }, true},
		{"bad name >64 runes", func(p *ThemePack) { p.Name = strings.Repeat("a", 65) }, true},
		{"bad baseTheme", func(p *ThemePack) { p.BaseTheme = "neon" }, true},
		{"bad accentPreset", func(p *ThemePack) { p.AccentPreset = "cobalt" }, true},
		{"bad accentHex short", func(p *ThemePack) { p.AccentHex = "#FFF" }, true},
		{"bad accentHex non-hex", func(p *ThemePack) { p.AccentHex = "#GGGGGG" }, true},
		{"bad accentHex no hash", func(p *ThemePack) { p.AccentHex = "D71921" }, true},
		{"bad dotDensity", func(p *ThemePack) { p.DotDensity = "ultra" }, true},
		{"cornerRadiusScale negative", func(p *ThemePack) { p.CornerRadiusScale = -0.01 }, true},
		{"cornerRadiusScale > 1.5", func(p *ThemePack) { p.CornerRadiusScale = 1.51 }, true},
		{"cornerRadiusScale NaN", func(p *ThemePack) { p.CornerRadiusScale = math.NaN() }, true},
		{"cornerRadiusScale Inf", func(p *ThemePack) { p.CornerRadiusScale = math.Inf(1) }, true},
		{"fontScale < 0.85", func(p *ThemePack) { p.FontScale = 0.84 }, true},
		{"fontScale > 1.25", func(p *ThemePack) { p.FontScale = 1.26 }, true},
		{"fontScale NaN", func(p *ThemePack) { p.FontScale = math.NaN() }, true},
		{"fontScale Inf", func(p *ThemePack) { p.FontScale = math.Inf(-1) }, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pack := DefaultThemePack()
			tc.mutate(&pack)
			err := pack.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() err=%v, wantErr=%v", err, tc.wantErr)
			}
		})
	}
}

func TestAll33WidgetTypesAndStepKinds(t *testing.T) {
	t.Parallel()

	canonical := []string{
		"button", "toggle", "fader", "sparkline", "gauge", "media", "mixer",
		"touchpad", "mirror", "terminal", "feed", "agent_status", "clock",
		"files", "notes", "processes", "sensors",
		"dial", "tally_vu", "safety_switch", "control_strip", "fleet_swimlane",
		"git_status", "meeting_bar", "snippet_vault", "beacon", "mirror_watch",
		"split_flap", "glyph_matrix", "core_matrix", "obs_scene", "scene_bridge", "wol",
	}
	if len(canonical) != 33 {
		t.Fatalf("expected 33 canonical types, got %d", len(canonical))
	}

	d := minimalValidDeck()
	d.Columns = 24
	d.Rows = 24
	d.Pages[0].Widgets = make([]MultiSpanWidget, 0, len(canonical))
	for i, wt := range canonical {
		if !IsValidWidgetType(wt) {
			t.Fatalf("IsValidWidgetType(%q) = false", wt)
		}
		d.Pages[0].Widgets = append(d.Pages[0].Widgets, MultiSpanWidget{
			ID:      fmt.Sprintf("w-%02d", i),
			Type:    wt,
			Col:     i % 24,
			Row:     i / 24,
			ColSpan: 1,
			RowSpan: 1,
		})
	}
	d.Macros = []MacroDef{
		{ID: "m-glyph", Label: "Glyph", Steps: []MacroStep{{Kind: "glyph", Target: "g1"}}},
	}
	d.Collections = []TriggerCollection{
		{
			ID:      "c1",
			Enabled: true,
			Triggers: []Trigger{
				{
					ID:    "t1",
					Event: "on_mcp_event",
					Actions: []TriggerStep{
						{Kind: "set_glyph", Target: "g1"},
						{Kind: "set_beacon", Target: "b1"},
					},
				},
			},
		},
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("expected all 33 widget types and new step kinds valid: %v", err)
	}

	for _, badType := range []string{"unknown", "not_a_widget"} {
		bad := minimalValidDeck()
		bad.Pages[0].Widgets[0].Type = badType
		if err := bad.Validate(); err == nil {
			t.Fatalf("expected widget type %q to fail validation", badType)
		}
	}

	badTrig := minimalValidDeck()
	badTrig.Collections = []TriggerCollection{{
		ID:       "c1",
		Triggers: []Trigger{{ID: "t1", Actions: []TriggerStep{{Kind: "shell.exec"}}}},
	}}
	if err := badTrig.Validate(); err == nil {
		t.Fatal("expected invalid TriggerStep.Kind to fail validation")
	}
}

func TestSnippetIsShellAndValidation(t *testing.T) {
	t.Parallel()

	if (SnippetDef{ID: "a", Title: "A", Body: "ls"}).IsShell() {
		t.Fatal("expected non-shell snippet IsShell()=false")
	}
	if !(SnippetDef{ID: "b", Title: "B", Body: "ls", Shell: true}).IsShell() {
		t.Fatal("expected Shell:true snippet IsShell()=true")
	}
	if !(SnippetDef{ID: "c", Title: "C", Body: "ls", Tags: []string{"ops", "shell"}}).IsShell() {
		t.Fatal("expected tag 'shell' snippet IsShell()=true")
	}

	cases := []struct {
		name    string
		mutate  func(*Deck)
		wantErr bool
	}{
		{"valid snippets", func(d *Deck) {
			d.Snippets = []SnippetDef{
				{ID: "snip-1", Title: "Build", Body: strings.Repeat("x", MaxSnippetBodyBytes), Shell: true},
				{ID: "snip_2", Title: "Greet", Body: "hello", Tags: []string{"prompt"}},
			}
		}, false},
		{"too many snippets", func(d *Deck) {
			for i := 0; i < MaxSnippets+1; i++ {
				d.Snippets = append(d.Snippets, SnippetDef{ID: fmt.Sprintf("s-%d", i), Title: "T", Body: "ok"})
			}
		}, true},
		{"duplicate snippet id", func(d *Deck) {
			d.Snippets = []SnippetDef{
				{ID: "dup", Title: "One", Body: "1"},
				{ID: "dup", Title: "Two", Body: "2"},
			}
		}, true},
		{"invalid snippet slug", func(d *Deck) {
			d.Snippets = []SnippetDef{{ID: "Bad Slug", Title: "T", Body: "1"}}
		}, true},
		{"empty snippet title", func(d *Deck) {
			d.Snippets = []SnippetDef{{ID: "ok", Title: " ", Body: "1"}}
		}, true},
		{"empty snippet body", func(d *Deck) {
			d.Snippets = []SnippetDef{{ID: "ok", Title: "T", Body: ""}}
		}, true},
		{"oversized snippet body", func(d *Deck) {
			d.Snippets = []SnippetDef{{ID: "ok", Title: "T", Body: strings.Repeat("a", MaxSnippetBodyBytes+1)}}
		}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := minimalValidDeck()
			tc.mutate(d)
			err := d.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() err=%v, wantErr=%v", err, tc.wantErr)
			}
		})
	}
}

func TestCalendarValidationAndNormalization(t *testing.T) {
	t.Parallel()

	d := minimalValidDeck()
	d.Calendar = &CalendarConfig{
		ICSPaths:   []string{"/tmp/work.ics"},
		CalDAVURL:  "https://cal.example.com/dav",
		CalDAVUser: "alice",
		PollSec:    0,
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("valid calendar failed: %v", err)
	}
	if d.Calendar.PollSec != 120 {
		t.Fatalf("expected default PollSec 120, got %d", d.Calendar.PollSec)
	}

	d.Calendar.PollSec = 5
	if err := d.Validate(); err != nil {
		t.Fatalf("clamp low PollSec failed: %v", err)
	}
	if d.Calendar.PollSec != 30 {
		t.Fatalf("expected PollSec clamped to 30, got %d", d.Calendar.PollSec)
	}

	d.Calendar.PollSec = 9999
	if err := d.Validate(); err != nil {
		t.Fatalf("clamp high PollSec failed: %v", err)
	}
	if d.Calendar.PollSec != 3600 {
		t.Fatalf("expected PollSec clamped to 3600, got %d", d.Calendar.PollSec)
	}

	badICS := minimalValidDeck()
	badICS.Calendar = &CalendarConfig{ICSPaths: []string{"/tmp/not-ics.txt"}}
	if err := badICS.Validate(); err == nil {
		t.Fatal("expected non-.ics path rejected")
	}

	tooManyICS := minimalValidDeck()
	tooManyICS.Calendar = &CalendarConfig{ICSPaths: make([]string, MaxICSPaths+1)}
	for i := range tooManyICS.Calendar.ICSPaths {
		tooManyICS.Calendar.ICSPaths[i] = fmt.Sprintf("/tmp/%d.ics", i)
	}
	if err := tooManyICS.Validate(); err == nil {
		t.Fatal("expected >8 icsPaths rejected")
	}

	for _, tc := range []struct {
		raw     string
		wantErr bool
	}{
		{"https://cal.example.com/dav/user", false},
		{"http://127.0.0.1:5232/user", false},
		{"http://[::1]:5232/user", false},
		{"http://localhost:5232/user", false},
		{"http://192.168.1.20:5232/user", true}, // plain http disallowed for non-loopback
		{"https://user:pass@cal.example.com/dav", true},
		{"https://169.254.169.254/latest/meta-data", true},
		{"https://[fe80::1]/dav", true},
		{"https://0.0.0.0/dav", true},
		{"https://224.0.0.1/dav", true},
		{"ftp://cal.example.com/dav", true},
	} {
		err := ValidateCalDAVURLString(tc.raw)
		if (err != nil) != tc.wantErr {
			t.Errorf("ValidateCalDAVURLString(%q) err=%v, wantErr=%v", tc.raw, err, tc.wantErr)
		}
	}
}

func TestIntegrationsAndLANBrokerValidation(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		broker  string
		wantErr bool
	}{
		{"127.0.0.1:1883", false},
		{"tcp://192.168.1.50:1883", false},
		{"tcp://10.0.0.4:1883", false},
		{"tcp://172.16.5.4:1883", false},
		{"tcp://100.64.0.2:1883", false},
		{"mqtts://192.168.1.50:8883", false},
		{"tls://10.0.0.4:8883", false},
		{"tcp://[fd00::1]:1883", false},
		{"mosquitto.local:1883", false},
		{"homebox.ts.net:1883", false},
		{"mosquitto:1883", false},
		{"broker.hivemq.com:1883", true},
		{"8.8.8.8:1883", true},
		{"169.254.169.254:1883", true},
		{"0.0.0.0:1883", true},
		{"224.0.0.1:1883", true},
		{"ssl://192.168.1.50:8883", true},
		{"tcp://user:pass@192.168.1.50:1883", true},
		{"192.168.1.50:99999", true},
		{"", true},
	} {
		err := ValidateLANBroker(tc.broker)
		if (err != nil) != tc.wantErr {
			t.Errorf("ValidateLANBroker(%q) err=%v, wantErr=%v", tc.broker, err, tc.wantErr)
		}
	}

	d := minimalValidDeck()
	d.Integrations = &IntegrationConfig{
		OBS: &OBSConfig{Enabled: true, URL: "ws://127.0.0.1:4455"},
		MQTT: &MQTTConfig{
			Enabled: true,
			Broker:  "192.168.1.10:1883",
			Scenes: []MQTTScene{
				{ID: "desk-focus", Label: "Focus", Topic: "desk/scene", Payload: "focus", QoS: 1},
			},
		},
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("valid integrations failed: %v", err)
	}

	badOBS := minimalValidDeck()
	badOBS.Integrations = &IntegrationConfig{OBS: &OBSConfig{Enabled: true, URL: "http://127.0.0.1:4455"}}
	if err := badOBS.Validate(); err == nil {
		t.Fatal("expected non-ws OBS URL rejected")
	}

	badMQTT := minimalValidDeck()
	badMQTT.Integrations = &IntegrationConfig{MQTT: &MQTTConfig{Enabled: true, Broker: "8.8.8.8:1883"}}
	if err := badMQTT.Validate(); err == nil {
		t.Fatal("expected public MQTT broker rejected in Deck.Validate()")
	}

	badQoS := minimalValidDeck()
	badQoS.Integrations = &IntegrationConfig{
		MQTT: &MQTTConfig{
			Enabled: true,
			Broker:  "127.0.0.1:1883",
			Scenes:  []MQTTScene{{ID: "s1", Topic: "t/1", QoS: 2}},
		},
	}
	if err := badQoS.Validate(); err == nil {
		t.Fatal("expected MQTT QoS 2 rejected")
	}
}

func TestFleetHostAndGlyphValidation(t *testing.T) {
	t.Parallel()

	validFP := strings.Repeat("a", 64)
	d := minimalValidDeck()
	d.FleetHosts = []FleetHostRef{
		{
			ID:        "workstation-1",
			Name:      "Workstation",
			Origin:    "https://192.168.1.42:9443",
			CertFP:    validFP,
			TLS:       true,
			MAC:       "AA:BB:CC:DD:EE:FF",
			Broadcast: "192.168.1.255",
		},
		{
			ID:     "pi-node",
			Name:   "Pi Node",
			Origin: "http://100.80.1.5:9443",
		},
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("valid fleetHosts failed: %v", err)
	}

	for _, tc := range []struct {
		name string
		host FleetHostRef
	}{
		{"public origin", FleetHostRef{ID: "pub", Name: "Pub", Origin: "https://evil.example.com", CertFP: validFP, TLS: true}},
		{"https missing certFp", FleetHostRef{ID: "nofp", Name: "NoFP", Origin: "https://192.168.1.2:9443", TLS: true}},
		{"tls true with http", FleetHostRef{ID: "httptls", Name: "HTTP", Origin: "http://192.168.1.2:9443", TLS: true}},
		{"invalid mac", FleetHostRef{ID: "badmac", Name: "MAC", Origin: "http://192.168.1.2:9443", MAC: "ZZ:BB:CC:DD:EE:FF"}},
		{"public broadcast", FleetHostRef{ID: "badbcast", Name: "BC", Origin: "http://192.168.1.2:9443", Broadcast: "8.8.8.8"}},
		{"userinfo in origin", FleetHostRef{ID: "uinfo", Name: "UI", Origin: "http://user:pass@192.168.1.2:9443"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bad := minimalValidDeck()
			bad.FleetHosts = []FleetHostRef{tc.host}
			if err := bad.Validate(); err == nil {
				t.Fatalf("expected fleet host %q to fail validation", tc.name)
			}
		})
	}

	// GlyphAnimation validation.
	row := strings.Repeat("#", 16)
	rows := make([]string, 16)
	for i := range rows {
		rows[i] = row
	}
	anim := GlyphAnimation{
		TileID: "glyph-1",
		Name:   "Pulse",
		Loop:   true,
		Frames: []GlyphFrame{
			{Pixels: rows, Palette: map[string]string{"#": "#D71921"}, DurationMs: 250},
		},
	}
	if err := anim.Validate(); err != nil {
		t.Fatalf("valid GlyphAnimation failed: %v", err)
	}

	badAnim := anim
	badAnim.Frames = []GlyphFrame{{Pixels: rows[:15]}}
	if err := badAnim.Validate(); err == nil {
		t.Fatal("expected 15-row GlyphFrame to fail validation")
	}

	badRow := append([]string(nil), rows...)
	badRow[0] = "short"
	badAnim2 := anim
	badAnim2.Frames = []GlyphFrame{{Pixels: badRow}}
	if err := badAnim2.Validate(); err == nil {
		t.Fatal("expected short-row GlyphFrame to fail validation")
	}

	badDur := anim
	badDur.Frames = []GlyphFrame{{Pixels: rows, DurationMs: 10}}
	if err := badDur.Validate(); err == nil {
		t.Fatal("expected durationMs < 50 to fail validation")
	}

	if IsLANAddr(netip.MustParseAddr("8.8.8.8")) || IsLANAddr(netip.MustParseAddr("169.254.1.1")) {
		t.Fatal("expected public and link-local addresses rejected by IsLANAddr")
	}
	if !IsLANAddr(netip.MustParseAddr("100.100.100.100")) || !IsLANAddr(netip.MustParseAddr("fd12::1")) {
		t.Fatal("expected Tailscale CGNAT and IPv6 ULA accepted by IsLANAddr")
	}
}
