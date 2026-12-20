package domain

import (
	"testing"
)

func TestScopesAndValidation(t *testing.T) {
	t.Parallel()

	t.Run("NormalizeScopes", func(t *testing.T) {
		t.Parallel()
		got, err := NormalizeScopes([]Scope{ScopeHUDView, ScopeHUDView, ScopeTelemetryRead})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if len(got) != 2 || got[0] != ScopeHUDView || got[1] != ScopeTelemetryRead {
			t.Fatalf("got %v", got)
		}
		if _, err := NormalizeScopes([]Scope{"bogus:scope"}); err == nil {
			t.Fatal("expected error for unknown scope")
		}
	})

	t.Run("RiskAndInterlock", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			scope    Scope
			highRisk bool
			armReq   bool
		}{
			{ScopeHUDView, false, false},
			{ScopeTelemetryRead, false, false},
			{ScopeMacrosExec, false, false},
			{ScopeInputPointer, true, false},
			{ScopeInputKeyboard, true, false},
			{ScopeTerminalPTY, true, true},
			{ScopeOpsAdmin, true, true},
		}
		for _, tc := range cases {
			if IsHighRiskScope(tc.scope) != tc.highRisk {
				t.Errorf("IsHighRiskScope(%s) = %v, want %v", tc.scope, !tc.highRisk, tc.highRisk)
			}
			if RequiresArmInterlock(tc.scope) != tc.armReq {
				t.Errorf("RequiresArmInterlock(%s) = %v, want %v", tc.scope, !tc.armReq, tc.armReq)
			}
		}
	})

	t.Run("PairedDeviceHasScope", func(t *testing.T) {
		t.Parallel()
		active := PairedDevice{Scopes: DefaultNonOwnerScopes()}
		if !active.HasScope(ScopeHUDView) || active.HasScope(ScopeOpsAdmin) {
			t.Fatalf("unexpected scope check on active device: %+v", active)
		}
		revoked := PairedDevice{Scopes: AllScopes(), Revoked: true}
		if revoked.HasScope(ScopeHUDView) {
			t.Fatal("revoked device must have zero scopes")
		}
	})
}

func TestDeckValidateTable(t *testing.T) {
	t.Parallel()
	valid := func() *Deck {
		return &Deck{
			Name:    "Test",
			Columns: 6,
			Rows:    4,
			Pages: []Page{
				{
					ID: "p1", Title: "Main",
					Widgets: []MultiSpanWidget{{ID: "w1", Type: "clock", Col: 0, Row: 0, ColSpan: 2, RowSpan: 1, Scope: ScopeHUDView}},
				},
			},
		}
	}
	cases := []struct {
		name    string
		mutate  func(d *Deck)
		wantErr bool
	}{
		{"valid", func(d *Deck) {}, false},
		{"nil deck", nil, true},
		{"empty name", func(d *Deck) { d.Name = " " }, true},
		{"cols too high", func(d *Deck) { d.Columns = 25 }, true},
		{"rows zero", func(d *Deck) { d.Rows = 0 }, true},
		{"no pages", func(d *Deck) { d.Pages = nil }, true},
		{"duplicate page id", func(d *Deck) { d.Pages = append(d.Pages, Page{ID: "p1", Title: "Dup"}) }, true},
		{"duplicate widget id", func(d *Deck) {
			d.Pages[0].Widgets = append(d.Pages[0].Widgets, MultiSpanWidget{ID: "w1", Type: "button", Col: 2, Row: 0})
		}, true},
		{"widget out of bounds", func(d *Deck) { d.Pages[0].Widgets[0].Col = 5 }, true},
		{"invalid widget scope", func(d *Deck) { d.Pages[0].Widgets[0].Scope = "invalid:x" }, true},
		{"maxLoops exceeded", func(d *Deck) {
			d.Collections = []TriggerCollection{{ID: "c1", Triggers: []Trigger{{ID: "t1", MaxLoops: 11}}}}
		}, true},
		{"valid service probes", func(d *Deck) {
			d.ServiceProbes = []ServiceProbe{
				{ID: "p1", Name: "Web", Target: "http://127.0.0.1:8080"},
				{ID: "p2", Name: "HTTPS", Target: "https://example.com"},
				{ID: "p3", Name: "DNS", Target: "tcp://127.0.0.1:53"},
			}
		}, false},
		{"too many service probes", func(d *Deck) {
			for i := 0; i < 33; i++ {
				d.ServiceProbes = append(d.ServiceProbes, ServiceProbe{Name: "S", Target: "tcp://127.0.0.1:53"})
			}
		}, true},
		{"empty service probe name", func(d *Deck) {
			d.ServiceProbes = []ServiceProbe{{Name: "  ", Target: "tcp://127.0.0.1:53"}}
		}, true},
		{"invalid service probe scheme", func(d *Deck) {
			d.ServiceProbes = []ServiceProbe{{Name: "Bad", Target: "udp://127.0.0.1:53"}}
		}, true},
		{"empty service probe host", func(d *Deck) {
			d.ServiceProbes = []ServiceProbe{{Name: "Bad", Target: "http://"}}
		}, true},
		{"valid macro steps", func(d *Deck) {
			d.Macros = []MacroDef{
				{ID: "m1", Label: "M1", Steps: []MacroStep{
					{Kind: "note", Target: "hi"},
					{Kind: "delay", DelayMs: 5000},
					{Kind: "delay", DelayMs: 5000},
				}},
			}
		}, false},
		{"too many macro steps", func(d *Deck) {
			steps := make([]MacroStep, 17)
			for i := range steps {
				steps[i] = MacroStep{Kind: "note", Target: "x"}
			}
			d.Macros = []MacroDef{{ID: "m1", Steps: steps}}
		}, true},
		{"invalid macro step kind", func(d *Deck) {
			d.Macros = []MacroDef{{ID: "m1", Steps: []MacroStep{{Kind: "shell", Target: "rm"}}}}
		}, true},
		{"macro step negative delay", func(d *Deck) {
			d.Macros = []MacroDef{{ID: "m1", Steps: []MacroStep{{Kind: "delay", DelayMs: -1}}}}
		}, true},
		{"macro step delay > 5000", func(d *Deck) {
			d.Macros = []MacroDef{{ID: "m1", Steps: []MacroStep{{Kind: "delay", DelayMs: 5001}}}}
		}, true},
		{"macro total delay > 10000", func(d *Deck) {
			d.Macros = []MacroDef{{ID: "m1", Steps: []MacroStep{
				{Kind: "delay", DelayMs: 4000},
				{Kind: "delay", DelayMs: 4000},
				{Kind: "delay", DelayMs: 2001},
			}}}
		}, true},
		{"macro direct cycle", func(d *Deck) {
			d.Macros = []MacroDef{{ID: "m1", Steps: []MacroStep{{Kind: "macro", Target: "m1"}}}}
		}, true},
		{"macro indirect cycle", func(d *Deck) {
			d.Macros = []MacroDef{
				{ID: "m1", Steps: []MacroStep{{Kind: "macro", Target: "m2"}}},
				{ID: "m2", Steps: []MacroStep{{Kind: "macro", Target: "m3"}}},
				{ID: "m3", Steps: []MacroStep{{Kind: "macro", Target: "m1"}}},
			}
		}, true},
		{"macro depth == 4 allowed", func(d *Deck) {
			d.Macros = []MacroDef{
				{ID: "m0", Steps: []MacroStep{{Kind: "macro", Target: "m1"}}},
				{ID: "m1", Steps: []MacroStep{{Kind: "macro", Target: "m2"}}},
				{ID: "m2", Steps: []MacroStep{{Kind: "macro", Target: "m3"}}},
				{ID: "m3", Steps: []MacroStep{{Kind: "macro", Target: "m4"}}},
				{ID: "m4", Steps: []MacroStep{{Kind: "note", Target: "leaf"}}},
			}
		}, false},
		{"macro depth > 4 rejected", func(d *Deck) {
			d.Macros = []MacroDef{
				{ID: "m0", Steps: []MacroStep{{Kind: "macro", Target: "m1"}}},
				{ID: "m1", Steps: []MacroStep{{Kind: "macro", Target: "m2"}}},
				{ID: "m2", Steps: []MacroStep{{Kind: "macro", Target: "m3"}}},
				{ID: "m3", Steps: []MacroStep{{Kind: "macro", Target: "m4"}}},
				{ID: "m4", Steps: []MacroStep{{Kind: "macro", Target: "m5"}}},
				{ID: "m5", Steps: []MacroStep{{Kind: "note", Target: "too-deep"}}},
			}
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var d *Deck
			if tc.mutate != nil {
				d = valid()
				tc.mutate(d)
			}
			err := d.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() err=%v, wantErr=%v", err, tc.wantErr)
			}
		})
	}
}
