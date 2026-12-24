package domain

import (
	"math"
	"slices"
	"testing"
)

var canonicalWidgetTypes = map[string]bool{
	"button":       true,
	"toggle":       true,
	"fader":        true,
	"sparkline":    true,
	"gauge":        true,
	"media":        true,
	"mixer":        true,
	"touchpad":     true,
	"mirror":       true,
	"terminal":     true,
	"feed":         true,
	"agent_status": true,
	"clock":        true,
	"files":        true,
	"notes":        true,
	"processes":    true,
	"sensors":      true,
}

func TestStarterTemplatesValidityAndIsolation(t *testing.T) {
	t.Parallel()

	templates := StarterTemplates()
	wantIDs := []string{
		"obs-broadcast",
		"kubernetes-ops",
		"ai-coding-fleet",
		"sim-racing-telemetry",
	}
	if len(templates) != len(wantIDs) {
		t.Fatalf("expected %d templates, got %d", len(wantIDs), len(templates))
	}

	for i, wantID := range wantIDs {
		tpl := templates[i]
		if tpl.ID != wantID {
			t.Errorf("template[%d].ID = %q, want %q", i, tpl.ID, wantID)
		}
		if tpl.Name == "" || tpl.Category == "" || tpl.Description == "" {
			t.Errorf("template %q missing metadata fields", tpl.ID)
		}
		if err := tpl.Deck.Validate(); err != nil {
			t.Fatalf("template %q Deck.Validate() failed: %v", tpl.ID, err)
		}
		if len(tpl.Deck.StickyWidgets) != 0 {
			t.Errorf("template %q expected empty StickyWidgets, got %d", tpl.ID, len(tpl.Deck.StickyWidgets))
		}
		if len(tpl.Deck.AudioProfiles) != 3 {
			t.Errorf("template %q expected 3 DefaultAudioProfiles, got %d", tpl.ID, len(tpl.Deck.AudioProfiles))
		}
		if tpl.PageCount != len(tpl.Deck.Pages) {
			t.Errorf("template %q PageCount=%d != len(Pages)=%d", tpl.ID, tpl.PageCount, len(tpl.Deck.Pages))
		}

		widgetCount := 0
		for _, p := range tpl.Deck.Pages {
			cols, rows := tpl.Deck.Columns, tpl.Deck.Rows
			if p.Columns > 0 {
				cols = p.Columns
			}
			if p.Rows > 0 {
				rows = p.Rows
			}
			grid := make([][]string, rows)
			for r := range grid {
				grid[r] = make([]string, cols)
			}
			for _, w := range p.Widgets {
				widgetCount++
				if !canonicalWidgetTypes[w.Type] {
					t.Errorf("template %q page %q widget %q uses non-canonical type %q", tpl.ID, p.ID, w.ID, w.Type)
				}
				if w.Scope != "" && !IsValidScope(w.Scope) {
					t.Errorf("template %q page %q widget %q uses invalid scope %q", tpl.ID, p.ID, w.ID, w.Scope)
				}
				for r := w.Row; r < w.Row+w.RowSpan; r++ {
					for c := w.Col; c < w.Col+w.ColSpan; c++ {
						if prev := grid[r][c]; prev != "" {
							t.Errorf("template %q page %q widget %q overlaps %q at (%d,%d)", tpl.ID, p.ID, w.ID, prev, c, r)
						}
						grid[r][c] = w.ID
					}
				}
			}
		}
		if tpl.WidgetCount != widgetCount {
			t.Errorf("template %q WidgetCount=%d != actual %d", tpl.ID, tpl.WidgetCount, widgetCount)
		}

		found, ok := FindStarterTemplate(wantID)
		if !ok || found.ID != wantID {
			t.Fatalf("FindStarterTemplate(%q) failed: ok=%v", wantID, ok)
		}
	}

	if _, ok := FindStarterTemplate("does-not-exist"); ok {
		t.Fatal("expected FindStarterTemplate to return false for unknown id")
	}

	// Mutating a returned template must not leak into subsequent calls.
	templates[0].Deck.Pages[0].Title = "MUTATED"
	fresh, ok := FindStarterTemplate("obs-broadcast")
	if !ok || fresh.Deck.Pages[0].Title == "MUTATED" {
		t.Fatal("StarterTemplates did not return isolated copies")
	}
}

func TestAudioProfileValidationAndMacroSteps(t *testing.T) {
	t.Parallel()

	defs := DefaultAudioProfiles()
	if len(defs) != 3 {
		t.Fatalf("expected 3 default audio profiles, got %d", len(defs))
	}
	want := map[string]struct {
		name string
		vol  float64
	}{
		"focus":  {"Focus", 0.35},
		"call":   {"Call", 0.70},
		"stream": {"Stream", 0.85},
	}
	for _, ap := range defs {
		exp, ok := want[ap.ID]
		if !ok {
			t.Fatalf("unexpected default profile %q", ap.ID)
		}
		if ap.Name != exp.name || ap.MasterVolume != exp.vol || ap.MasterMuted {
			t.Fatalf("unexpected default profile %+v", ap)
		}
	}

	base := func() *Deck {
		return &Deck{
			Name:          "Audio Test",
			Columns:       6,
			Rows:          4,
			AudioProfiles: DefaultAudioProfiles(),
			Pages: []Page{
				{ID: "p1", Title: "Main", Widgets: []MultiSpanWidget{
					{ID: "w1", Type: "clock", Col: 0, Row: 0, ColSpan: 2, RowSpan: 1, Scope: ScopeHUDView},
				}},
			},
		}
	}

	cases := []struct {
		name    string
		mutate  func(*Deck)
		wantErr bool
	}{
		{"defaults valid", func(d *Deck) {}, false},
		{"boundary volumes valid", func(d *Deck) {
			d.AudioProfiles = []AudioRoutingProfile{
				{
					ID:           "boost",
					Name:         "Boost",
					MasterVolume: 1.5,
					Apps:         []AudioAppRule{{Name: "OBS", Volume: 0.0}, {Name: "Game", Volume: 1.5}},
				},
			}
		}, false},
		{"empty profile id", func(d *Deck) {
			d.AudioProfiles = []AudioRoutingProfile{{ID: "  ", Name: "Empty", MasterVolume: 0.5}}
		}, true},
		{"duplicate profile id", func(d *Deck) {
			d.AudioProfiles = append(d.AudioProfiles, AudioRoutingProfile{ID: "focus", Name: "Dup", MasterVolume: 0.5})
		}, true},
		{"master volume negative", func(d *Deck) {
			d.AudioProfiles[0].MasterVolume = -0.01
		}, true},
		{"master volume over 1.5", func(d *Deck) {
			d.AudioProfiles[0].MasterVolume = 1.51
		}, true},
		{"master volume NaN", func(d *Deck) {
			d.AudioProfiles[0].MasterVolume = math.NaN()
		}, true},
		{"master volume Inf", func(d *Deck) {
			d.AudioProfiles[0].MasterVolume = math.Inf(1)
		}, true},
		{"app volume out of range", func(d *Deck) {
			d.AudioProfiles[0].Apps = []AudioAppRule{{Name: "Browser", Volume: 1.6}}
		}, true},
		{"app volume negative", func(d *Deck) {
			d.AudioProfiles[0].Apps = []AudioAppRule{{Name: "Browser", Volume: -0.1}}
		}, true},
		{"macro audio profile with args[0]", func(d *Deck) {
			d.Macros = []MacroDef{{ID: "m1", Steps: []MacroStep{{Kind: "audio", Target: "profile", Args: []string{"focus"}}}}}
		}, false},
		{"macro audio profile missing args", func(d *Deck) {
			d.Macros = []MacroDef{{ID: "m1", Steps: []MacroStep{{Kind: "audio", Target: "profile"}}}}
		}, true},
		{"macro audio profile blank arg", func(d *Deck) {
			d.Macros = []MacroDef{{ID: "m1", Steps: []MacroStep{{Kind: "audio", Target: "profile", Args: []string{"  "}}}}}
		}, true},
		{"macro audio profile colon syntax valid", func(d *Deck) {
			d.Macros = []MacroDef{{ID: "m1", Steps: []MacroStep{{Kind: "audio", Target: "profile:call"}}}}
		}, false},
		{"macro audio profile colon empty id", func(d *Deck) {
			d.Macros = []MacroDef{{ID: "m1", Steps: []MacroStep{{Kind: "audio", Target: "profile:"}}}}
		}, true},
		{"macro audio profile colon blank id", func(d *Deck) {
			d.Macros = []MacroDef{{ID: "m1", Steps: []MacroStep{{Kind: "audio", Target: "profile:  "}}}}
		}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := base()
			tc.mutate(d)
			err := d.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() err=%v, wantErr=%v", err, tc.wantErr)
			}
		})
	}
}

func TestMergeDeckWithTemplateRemappingAndDedup(t *testing.T) {
	t.Parallel()

	base := Deck{
		Version:      1,
		Name:         "Custom Base",
		Theme:        "dark",
		ClockMode:    "dotmatrix",
		Columns:      6,
		Rows:         4,
		ActivePageID: "main",
		AudioProfiles: []AudioRoutingProfile{
			{ID: "focus", Name: "My Custom Focus", MasterVolume: 0.42},
		},
		AllowlistedMCP: []string{"go_main"},
		Macros: []MacroDef{
			{ID: "go_main", Label: "Base Macro", Steps: []MacroStep{{Kind: "note", Target: "base"}}},
		},
		Collections: []TriggerCollection{
			{
				ID:      "base-col",
				Enabled: true,
				Triggers: []Trigger{
					{
						ID:    "base-tr",
						Event: "on_client_connect",
						Actions: []TriggerStep{
							{Kind: "page.select", Target: "main"},
							{Kind: "macro.exec", Target: "go_main"},
						},
					},
				},
			},
		},
		Pages: []Page{
			{
				ID:      "main",
				Title:   "MAIN",
				Columns: 6,
				Rows:    4,
				Widgets: []MultiSpanWidget{
					{
						ID: "w-shared", Type: "button", Title: "BASE BTN",
						Col: 0, Row: 0, ColSpan: 1, RowSpan: 1, Scope: ScopeMacrosExec,
						Action: &WidgetAction{Kind: "macro", Target: "go_main"},
					},
					{
						ID: "w-shared-1", Type: "button", Title: "BASE PAGE BTN",
						Col: 1, Row: 0, ColSpan: 1, RowSpan: 1, Scope: ScopeHUDView,
						Action: &WidgetAction{Kind: "page", Target: "main"},
					},
				},
			},
		},
	}

	tpl := Deck{
		Name:    "Template",
		Columns: 6,
		Rows:    4,
		Expressions: []ExpressionVar{
			{Name: "tpl_expr", Expression: "telemetry.cpu > 50"},
		},
		ServiceProbes: []ServiceProbe{
			{ID: "sp-tpl", Name: "Local", Target: "http://127.0.0.1:8080/healthz"},
		},
		AudioProfiles: []AudioRoutingProfile{
			{ID: "focus", Name: "Template Focus", MasterVolume: 0.35},
			{ID: "stream", Name: "Stream", MasterVolume: 0.85},
		},
		AllowlistedMCP: []string{"go_main", "tpl_leaf"},
		Macros: []MacroDef{
			{
				ID:    "go_main",
				Label: "Template Macro",
				Steps: []MacroStep{{Kind: "macro", Target: "tpl_leaf"}},
			},
			{
				ID:    "tpl_leaf",
				Label: "Leaf",
				Steps: []MacroStep{{Kind: "note", Target: "leaf"}},
			},
		},
		Collections: []TriggerCollection{
			{
				ID:      "tpl-col",
				Enabled: true,
				Triggers: []Trigger{
					{
						ID:    "tpl-tr",
						Event: "on_metric_threshold",
						Actions: []TriggerStep{
							{Kind: "page.select", Target: "main"},
							{Kind: "macro.exec", Target: "go_main"},
						},
					},
				},
			},
		},
		Pages: []Page{
			{
				ID:      "main",
				Title:   "TPL MAIN",
				Columns: 6,
				Rows:    4,
				Widgets: []MultiSpanWidget{
					{
						ID: "w-shared", Type: "button", Title: "TPL TO SELF",
						Col: 0, Row: 0, ColSpan: 1, RowSpan: 1, Scope: ScopeHUDView,
						Action: &WidgetAction{Kind: "page", Target: "main"},
					},
					{
						ID: "w-tpl-mac", Type: "button", Title: "TPL MACRO",
						Col: 1, Row: 0, ColSpan: 1, RowSpan: 1, Scope: ScopeMacrosExec,
						Action: &WidgetAction{Kind: "macro", Target: "go_main"},
					},
				},
			},
		},
	}

	merged := MergeDeckWithTemplate(base, tpl)
	if err := merged.Validate(); err != nil {
		t.Fatalf("merged deck invalid: %v", err)
	}

	// Base entries must remain untouched.
	if merged.Pages[0].ID != "main" {
		t.Fatalf("base page ID mutated: %q", merged.Pages[0].ID)
	}
	if merged.Pages[0].Widgets[0].ID != "w-shared" || merged.Pages[0].Widgets[0].Action.Target != "go_main" {
		t.Fatalf("base widget mutated: %+v", merged.Pages[0].Widgets[0])
	}
	if merged.Collections[0].Triggers[0].Actions[0].Target != "main" || merged.Collections[0].Triggers[0].Actions[1].Target != "go_main" {
		t.Fatalf("base trigger mutated: %+v", merged.Collections[0].Triggers[0].Actions)
	}

	// Colliding template page, widget, and macro IDs must be suffixed.
	if merged.Pages[1].ID != "main-1" {
		t.Fatalf("expected template page suffixed to main-1, got %q", merged.Pages[1].ID)
	}
	// w-shared and w-shared-1 both exist in base, so w-shared -> w-shared-2!
	if merged.Pages[1].Widgets[0].ID != "w-shared-2" {
		t.Fatalf("expected colliding widget suffixed to w-shared-2, got %q", merged.Pages[1].Widgets[0].ID)
	}
	if merged.Pages[1].Widgets[0].Action.Target != "main-1" {
		t.Fatalf("expected template page action remapped to main-1, got %q", merged.Pages[1].Widgets[0].Action.Target)
	}
	if merged.Pages[1].Widgets[1].Action.Target != "go_main-1" {
		t.Fatalf("expected template macro action remapped to go_main-1, got %q", merged.Pages[1].Widgets[1].Action.Target)
	}

	// Template trigger steps and AllowlistedMCP must remap to suffixed IDs.
	tplActions := merged.Collections[1].Triggers[0].Actions
	if tplActions[0].Target != "main-1" || tplActions[1].Target != "go_main-1" {
		t.Fatalf("expected template trigger actions remapped to (main-1, go_main-1), got %+v", tplActions)
	}
	if !slices.Contains(merged.AllowlistedMCP, "go_main") || !slices.Contains(merged.AllowlistedMCP, "go_main-1") || !slices.Contains(merged.AllowlistedMCP, "tpl_leaf") {
		t.Fatalf("unexpected AllowlistedMCP after merge: %v", merged.AllowlistedMCP)
	}

	// Base audio profile "focus" must not be overwritten; non-duplicate "stream" must be appended.
	if len(merged.AudioProfiles) != 2 {
		t.Fatalf("expected 2 audio profiles, got %d (%+v)", len(merged.AudioProfiles), merged.AudioProfiles)
	}
	if merged.AudioProfiles[0].MasterVolume != 0.42 || merged.AudioProfiles[1].ID != "stream" {
		t.Fatalf("unexpected merged audio profiles: %+v", merged.AudioProfiles)
	}

	// ServiceProbes and Expressions appended.
	if len(merged.ServiceProbes) != 1 || len(merged.Expressions) != 1 {
		t.Fatalf("expected 1 probe and 1 expr, got %d / %d", len(merged.ServiceProbes), len(merged.Expressions))
	}

	// Merging all 4 starter templates sequentially into base must remain valid.
	acc := base
	for _, st := range StarterTemplates() {
		acc = MergeDeckWithTemplate(acc, st.Deck)
		if err := acc.Validate(); err != nil {
			t.Fatalf("sequential merge with %q produced invalid deck: %v", st.ID, err)
		}
	}
}
