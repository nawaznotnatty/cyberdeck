package domain

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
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
		{"nested folders valid", func(d *Deck) {
			d.Folders = []PageFolder{
				{ID: "f-root", Title: "Operations", Order: 1},
				{ID: "f-sub", Title: "Agents", ParentID: "f-root", Order: 2},
				{ID: "f-leaf", Title: "Deploy", ParentID: "f-sub", Order: 1},
			}
			d.Pages[0].FolderID = "f-leaf"
			d.Pages[0].Order = 3
		}, false},
		{"empty folder id rejected", func(d *Deck) {
			d.Folders = []PageFolder{{ID: "  ", Title: "Root"}}
		}, true},
		{"duplicate folder id rejected", func(d *Deck) {
			d.Folders = []PageFolder{
				{ID: "f1", Title: "One"},
				{ID: "f1", Title: "Two"},
			}
		}, true},
		{"empty folder title rejected", func(d *Deck) {
			d.Folders = []PageFolder{{ID: "f1", Title: "  "}}
		}, true},
		{"folder self parent rejected", func(d *Deck) {
			d.Folders = []PageFolder{{ID: "f1", Title: "Self", ParentID: "f1"}}
		}, true},
		{"folder dangling parent rejected", func(d *Deck) {
			d.Folders = []PageFolder{{ID: "f1", Title: "Orphan", ParentID: "missing"}}
		}, true},
		{"folder 2-node cycle rejected", func(d *Deck) {
			d.Folders = []PageFolder{
				{ID: "f1", Title: "A", ParentID: "f2"},
				{ID: "f2", Title: "B", ParentID: "f1"},
			}
		}, true},
		{"folder 3-node cycle rejected", func(d *Deck) {
			d.Folders = []PageFolder{
				{ID: "f0", Title: "Entry", ParentID: "f1"},
				{ID: "f1", Title: "A", ParentID: "f2"},
				{ID: "f2", Title: "B", ParentID: "f3"},
				{ID: "f3", Title: "C", ParentID: "f1"},
			}
		}, true},
		{"page dangling folderId with folders rejected", func(d *Deck) {
			d.Folders = []PageFolder{{ID: "f1", Title: "Ops"}}
			d.Pages[0].FolderID = "missing"
		}, true},
		{"page dangling folderId without folders rejected", func(d *Deck) {
			d.Pages[0].FolderID = "missing"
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

func TestLegacyFolderlessDeckRoundtrip(t *testing.T) {
	t.Parallel()

	legacyJSON := `{
		"version": 1,
		"name": "Legacy Deck",
		"theme": "dark",
		"clockMode": "dotmatrix",
		"columns": 6,
		"rows": 4,
		"activePageId": "main",
		"stickyWidgets": [],
		"pages": [
			{
				"id": "main",
				"title": "Main",
				"widgets": [
					{"id": "w1", "type": "clock", "title": "Clock", "col": 0, "row": 0, "colSpan": 2, "rowSpan": 1}
				]
			}
		],
		"expressions": [],
		"collections": [],
		"macros": [],
		"allowlistedMcpActions": [],
		"audioProfiles": []
	}`

	var d Deck
	if err := json.Unmarshal([]byte(legacyJSON), &d); err != nil {
		t.Fatalf("Unmarshal legacy deck: %v", err)
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("Validate legacy deck: %v", err)
	}
	if len(d.Folders) != 0 || d.Pages[0].FolderID != "" || d.Pages[0].Order != 0 {
		t.Fatalf("expected empty folder fields on legacy deck, got folders=%+v page=%+v", d.Folders, d.Pages[0])
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("Marshal legacy deck: %v", err)
	}
	s := string(raw)
	for _, forbidden := range []string{`"folders"`, `"folderId"`, `"order"`} {
		if strings.Contains(s, forbidden) {
			t.Fatalf("expected %s to be omitted on legacy deck, got %s", forbidden, s)
		}
	}
}

func TestPageFolderJSONAndProjectProfile(t *testing.T) {
	t.Parallel()

	d := Deck{
		Version:      2,
		Name:         "Foldered Deck",
		Theme:        "dark",
		ClockMode:    "mono",
		Columns:      6,
		Rows:         4,
		ActivePageID: "p-agents",
		Folders: []PageFolder{
			{ID: "f-ops", Title: "Operations", Order: 1},
			{ID: "f-ai", Title: "AI Fleet", ParentID: "f-ops", Order: 2},
		},
		Pages: []Page{
			{
				ID:       "p-agents",
				Title:    "Agents",
				FolderID: "f-ai",
				Order:    1,
				Widgets: []MultiSpanWidget{
					{ID: "w1", Type: "agent_status", Title: "Agent", Col: 0, Row: 0, ColSpan: 2, RowSpan: 1},
				},
			},
		},
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var roundtrip Deck
	if err := json.Unmarshal(raw, &roundtrip); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if !reflect.DeepEqual(roundtrip.Folders, d.Folders) {
		t.Fatalf("Folders mismatch: got %+v want %+v", roundtrip.Folders, d.Folders)
	}
	if roundtrip.Pages[0].FolderID != "f-ai" || roundtrip.Pages[0].Order != 1 {
		t.Fatalf("Page folder fields mismatch: %+v", roundtrip.Pages[0])
	}

	projected := roundtrip.ProjectProfile("phone")
	if !reflect.DeepEqual(projected.Folders, d.Folders) {
		t.Fatalf("ProjectProfile did not preserve Folders: got %+v want %+v", projected.Folders, d.Folders)
	}
	if projected.Pages[0].FolderID != "f-ai" || projected.Pages[0].Order != 1 {
		t.Fatalf("ProjectProfile did not preserve Page folder fields: %+v", projected.Pages[0])
	}
}

func TestApprovalPromptToolPayloadRoundtrip(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC)

	t.Run("omits tool fields when empty", func(t *testing.T) {
		t.Parallel()
		ap := ApprovalPrompt{
			ID:        "apr-legacy",
			Title:     "Approve action?",
			Detail:    "legacy detail",
			Source:    "mcp",
			CreatedAt: now,
			ExpiresAt: now.Add(30 * time.Second),
			Status:    "pending",
		}
		raw, err := json.Marshal(ap)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		if strings.Contains(string(raw), "toolName") || strings.Contains(string(raw), "toolArgs") {
			t.Fatalf("expected toolName/toolArgs omitted when empty, got %s", string(raw))
		}
		var got ApprovalPrompt
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		if got.ToolName != "" || got.ToolArgs != nil {
			t.Fatalf("expected empty tool metadata, got %+v", got)
		}
	})

	t.Run("roundtrips toolName and toolArgs", func(t *testing.T) {
		t.Parallel()
		ap := ApprovalPrompt{
			ID:       "apr-tool",
			Title:    "Approve bash?",
			Detail:   "Run tests",
			Source:   "mcp",
			ToolName: "bash",
			ToolArgs: map[string]any{
				"command": "go test -race ./internal/domain/...",
				"flags":   []any{"-race", "-count=1"},
				"dryRun":  false,
			},
			CreatedAt: now,
			ExpiresAt: now.Add(30 * time.Second),
			Status:    "pending",
		}
		raw, err := json.Marshal(ap)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		var got ApprovalPrompt
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		if got.ToolName != "bash" {
			t.Fatalf("ToolName = %q, want %q", got.ToolName, "bash")
		}
		argsMap, ok := got.ToolArgs.(map[string]any)
		if !ok {
			t.Fatalf("ToolArgs type = %T, want map[string]any", got.ToolArgs)
		}
		if argsMap["command"] != "go test -race ./internal/domain/..." || argsMap["dryRun"] != false {
			t.Fatalf("unexpected ToolArgs roundtrip: %+v", argsMap)
		}
		flags, ok := argsMap["flags"].([]any)
		if !ok || len(flags) != 2 || flags[0] != "-race" {
			t.Fatalf("unexpected ToolArgs.flags roundtrip: %+v", argsMap["flags"])
		}
	})
}
