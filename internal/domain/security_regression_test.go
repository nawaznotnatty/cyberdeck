package domain

import (
	"strings"
	"testing"
)

func TestDomainValidationAndMergeDedupRegressions(t *testing.T) {
	t.Parallel()

	// Case-insensitive SnippetDef.IsShell().
	if !(SnippetDef{Tags: []string{"ops", "SHELL"}}).IsShell() {
		t.Fatal("expected uppercase SHELL tag to report IsShell()=true")
	}

	// Duplicate MacroDef.ID rejected.
	d := Deck{
		Name: "T", Columns: 6, Rows: 4,
		Pages:  []Page{{ID: "p1", Title: "P1"}},
		Macros: []MacroDef{{ID: "dup", Label: "A"}, {ID: "dup", Label: "B"}},
	}
	if err := d.Validate(); err == nil {
		t.Fatal("expected duplicate macro id to fail Validate()")
	}

	// ColSpan/RowSpan normalization persists on Deck slice elements.
	dNorm := Deck{
		Name: "T", Columns: 6, Rows: 4,
		Pages: []Page{{
			ID: "p1", Title: "P1",
			Widgets: []MultiSpanWidget{{ID: "w1", Type: "button", Col: 0, Row: 0, ColSpan: 0, RowSpan: 0}},
		}},
	}
	if err := dNorm.Validate(); err != nil {
		t.Fatalf("Validate dNorm: %v", err)
	}
	if dNorm.Pages[0].Widgets[0].ColSpan != 1 || dNorm.Pages[0].Widgets[0].RowSpan != 1 {
		t.Fatalf("expected ColSpan/RowSpan normalized to 1, got %+v", dNorm.Pages[0].Widgets[0])
	}

	// Probe target URL validation.
	for _, bad := range []string{"http://", "tcp://127.0.0.1", "tcp://127.0.0.1:99999", "http://bad host:80"} {
		if isValidProbeTarget(bad) {
			t.Errorf("expected probe target %q to be rejected", bad)
		}
	}
	for _, good := range []string{"http://127.0.0.1:8080/health", "https://example.com", "tcp://127.0.0.1:4455"} {
		if !isValidProbeTarget(good) {
			t.Errorf("expected probe target %q to be accepted", good)
		}
	}

	// ProjectProfile uses Deck.Columns / Deck.Rows instead of hardcoded 6x6.
	dWide := Deck{
		Name: "Wide", Columns: 10, Rows: 8,
		StickyWidgets: []MultiSpanWidget{{ID: "s1", Type: "clock", Col: 8, Row: 6, ColSpan: 2, RowSpan: 2}},
		Pages:         []Page{{ID: "p1", Title: "P1"}},
	}
	proj := dWide.ProjectProfile("tablet")
	if proj.StickyWidgets[0].Col != 8 || proj.StickyWidgets[0].Row != 6 {
		t.Fatalf("ProjectProfile clamped wide deck to 6x6: %+v", proj.StickyWidgets[0])
	}

	// ValidateOBSURL rejects userinfo and metadata literal IPs.
	for _, bad := range []string{"ws://user:pass@127.0.0.1:4455", "ws://169.254.169.254:4455", "wss://"} {
		if err := ValidateOBSURL(bad); err == nil {
			t.Errorf("expected ValidateOBSURL(%q) error", bad)
		}
	}
	if err := ValidateOBSURL("ws://127.0.0.1:4455"); err != nil {
		t.Fatalf("expected loopback OBS URL valid, got %v", err)
	}

	// MQTT scene topic validation rejects wildcards and NUL.
	for _, badTopic := range []string{"desk/+/cmd", "desk/#", "desk\x00bad", strings.Repeat("a", 65536)} {
		dm := Deck{
			Name: "MQ", Columns: 6, Rows: 4, Pages: []Page{{ID: "p1", Title: "P1"}},
			Integrations: &IntegrationConfig{MQTT: &MQTTConfig{
				Enabled: true, Broker: "127.0.0.1:1883",
				Scenes: []MQTTScene{{ID: "s1", Topic: badTopic, QoS: 0}},
			}},
		}
		if err := dm.Validate(); err == nil {
			t.Errorf("expected invalid MQTT topic %q to fail Validate()", badTopic)
		}
	}

	// MergeDeckWithTemplate deduplicates ServiceProbes, Expressions, and Collections.
	base := Deck{
		Name: "Base", Columns: 6, Rows: 4,
		Pages:         []Page{{ID: "p1", Title: "P1"}},
		ServiceProbes: []ServiceProbe{{ID: "sp1", Name: "API", Target: "http://127.0.0.1:8080"}},
		Expressions:   []ExpressionVar{{Name: "cpu_hi", Expression: "telemetry.cpu > 80"}},
		Collections:   []TriggerCollection{{ID: "col1", Name: "Alerts", Enabled: true}},
	}
	tpl := Deck{
		Name: "Tpl", Columns: 6, Rows: 4,
		Pages: []Page{{ID: "p2", Title: "P2"}},
		ServiceProbes: []ServiceProbe{
			{ID: "sp1", Name: "API Dup", Target: "http://127.0.0.1:8080"},
			{ID: "sp2", Name: "DB", Target: "tcp://127.0.0.1:5432"},
		},
		Expressions: []ExpressionVar{
			{Name: "cpu_hi", Expression: "telemetry.cpu > 90"},
			{Name: "mem_hi", Expression: "telemetry.mem > 80"},
		},
		Collections: []TriggerCollection{
			{ID: "col1", Name: "Alerts Dup", Enabled: false},
			{ID: "col2", Name: "Extra", Enabled: true},
		},
	}
	merged := MergeDeckWithTemplate(base, tpl)
	if len(merged.ServiceProbes) != 2 || len(merged.Expressions) != 2 || len(merged.Collections) != 2 {
		t.Fatalf("expected deduplicated counts (2,2,2), got (%d,%d,%d)", len(merged.ServiceProbes), len(merged.Expressions), len(merged.Collections))
	}
}
