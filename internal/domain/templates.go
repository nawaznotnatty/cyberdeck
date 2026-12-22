package domain

import (
	"encoding/json"
	"fmt"
	"strings"
)

// StarterTemplate describes a curated built-in deck template bundled with Cyberdeck.
type StarterTemplate struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category"`
	Description string `json:"description"`
	PageCount   int    `json:"pageCount"`
	WidgetCount int    `json:"widgetCount"`
	Deck        Deck   `json:"deck"`
}

// StarterTemplates returns fresh copies of the four curated starter deck templates.
func StarterTemplates() []StarterTemplate {
	defs := []StarterTemplate{
		buildOBSBroadcastTemplate(),
		buildKubernetesOpsTemplate(),
		buildAICodingFleetTemplate(),
		buildSimRacingTelemetryTemplate(),
	}
	for i := range defs {
		defs[i].PageCount = len(defs[i].Deck.Pages)
		widgets := 0
		for _, p := range defs[i].Deck.Pages {
			widgets += len(p.Widgets)
		}
		defs[i].WidgetCount = widgets
	}
	return defs
}

// FindStarterTemplate looks up a curated starter template by ID.
func FindStarterTemplate(id string) (StarterTemplate, bool) {
	for _, tpl := range StarterTemplates() {
		if tpl.ID == id {
			return tpl, true
		}
	}
	return StarterTemplate{}, false
}

// MergeDeckWithTemplate non-destructively appends template pages, macros, probes,
// expressions, collections, allowlisted MCP actions, and non-duplicate audio profiles
// into base without modifying existing base entries. Colliding page, widget, and macro
// IDs are suffixed (-<n>), and internal references within the merged template copy are remapped.
func MergeDeckWithTemplate(base Deck, tpl Deck) Deck {
	out := cloneDeck(base)
	src := cloneDeck(tpl)

	usedPages := make(map[string]bool, len(out.Pages)+len(src.Pages))
	for _, p := range out.Pages {
		if p.ID != "" {
			usedPages[p.ID] = true
		}
	}

	usedWidgets := make(map[string]bool, len(out.StickyWidgets))
	for _, w := range out.StickyWidgets {
		if w.ID != "" {
			usedWidgets[w.ID] = true
		}
	}
	for _, p := range out.Pages {
		for _, w := range p.Widgets {
			if w.ID != "" {
				usedWidgets[w.ID] = true
			}
		}
	}

	usedMacros := make(map[string]bool, len(out.Macros)+len(src.Macros))
	for _, m := range out.Macros {
		if m.ID != "" {
			usedMacros[m.ID] = true
		}
	}

	usedProfiles := make(map[string]bool, len(out.AudioProfiles))
	for _, ap := range out.AudioProfiles {
		normID := strings.ToLower(strings.TrimSpace(ap.ID))
		if normID != "" {
			usedProfiles[normID] = true
		}
	}

	pageMap := make(map[string]string, len(src.Pages))
	for i := range src.Pages {
		origPageID := src.Pages[i].ID
		newPageID := uniqueMergedID(origPageID, "page", usedPages)
		src.Pages[i].ID = newPageID
		if origPageID != "" {
			pageMap[origPageID] = newPageID
		}
		for j := range src.Pages[i].Widgets {
			src.Pages[i].Widgets[j].ID = uniqueMergedID(src.Pages[i].Widgets[j].ID, "widget", usedWidgets)
		}
	}

	macroMap := make(map[string]string, len(src.Macros))
	for i := range src.Macros {
		origMacroID := src.Macros[i].ID
		if origMacroID == "" {
			continue
		}
		newMacroID := uniqueMergedID(origMacroID, "macro", usedMacros)
		src.Macros[i].ID = newMacroID
		macroMap[origMacroID] = newMacroID
	}

	// Remap references inside the merged template copy only.
	for i := range src.Pages {
		for j := range src.Pages[i].Widgets {
			act := src.Pages[i].Widgets[j].Action
			if act == nil {
				continue
			}
			switch act.Kind {
			case "page":
				if mapped, ok := pageMap[act.Target]; ok {
					act.Target = mapped
				}
			case "macro":
				if mapped, ok := macroMap[act.Target]; ok {
					act.Target = mapped
				}
			}
		}
	}

	for i := range src.Macros {
		for j := range src.Macros[i].Steps {
			if src.Macros[i].Steps[j].Kind == "macro" {
				if mapped, ok := macroMap[src.Macros[i].Steps[j].Target]; ok {
					src.Macros[i].Steps[j].Target = mapped
				}
			}
		}
	}

	for i := range src.Collections {
		for j := range src.Collections[i].Triggers {
			for k := range src.Collections[i].Triggers[j].Actions {
				step := &src.Collections[i].Triggers[j].Actions[k]
				switch step.Kind {
				case "page.select":
					if mapped, ok := pageMap[step.Target]; ok {
						step.Target = mapped
					}
				case "macro.exec":
					if mapped, ok := macroMap[step.Target]; ok {
						step.Target = mapped
					}
				}
			}
		}
	}

	allowSet := make(map[string]bool, len(out.AllowlistedMCP)+len(src.AllowlistedMCP))
	for _, id := range out.AllowlistedMCP {
		allowSet[id] = true
	}
	for _, id := range src.AllowlistedMCP {
		if mapped, ok := macroMap[id]; ok {
			id = mapped
		}
		if id != "" && !allowSet[id] {
			allowSet[id] = true
			out.AllowlistedMCP = append(out.AllowlistedMCP, id)
		}
	}

	out.Pages = append(out.Pages, src.Pages...)
	out.Macros = append(out.Macros, src.Macros...)

	seenProbeIDs := make(map[string]bool, len(out.ServiceProbes))
	seenProbeTargets := make(map[string]bool, len(out.ServiceProbes))
	for _, sp := range out.ServiceProbes {
		if id := strings.ToLower(strings.TrimSpace(sp.ID)); id != "" {
			seenProbeIDs[id] = true
		}
		if tgt := strings.ToLower(strings.TrimSpace(sp.Target)); tgt != "" {
			seenProbeTargets[tgt] = true
		}
	}
	for _, sp := range src.ServiceProbes {
		id := strings.ToLower(strings.TrimSpace(sp.ID))
		tgt := strings.ToLower(strings.TrimSpace(sp.Target))
		if (id != "" && seenProbeIDs[id]) || (tgt != "" && seenProbeTargets[tgt]) {
			continue
		}
		if id != "" {
			seenProbeIDs[id] = true
		}
		if tgt != "" {
			seenProbeTargets[tgt] = true
		}
		out.ServiceProbes = append(out.ServiceProbes, sp)
	}

	seenExprs := make(map[string]bool, len(out.Expressions))
	for _, ev := range out.Expressions {
		if name := strings.ToLower(strings.TrimSpace(ev.Name)); name != "" {
			seenExprs[name] = true
		}
	}
	for _, ev := range src.Expressions {
		name := strings.ToLower(strings.TrimSpace(ev.Name))
		if name != "" && seenExprs[name] {
			continue
		}
		if name != "" {
			seenExprs[name] = true
		}
		out.Expressions = append(out.Expressions, ev)
	}

	seenCols := make(map[string]bool, len(out.Collections))
	for _, col := range out.Collections {
		if id := strings.ToLower(strings.TrimSpace(col.ID)); id != "" {
			seenCols[id] = true
		}
	}
	for _, col := range src.Collections {
		id := strings.ToLower(strings.TrimSpace(col.ID))
		if id != "" && seenCols[id] {
			continue
		}
		if id != "" {
			seenCols[id] = true
		}
		out.Collections = append(out.Collections, col)
	}

	for _, ap := range src.AudioProfiles {
		normID := strings.ToLower(strings.TrimSpace(ap.ID))
		if normID == "" || usedProfiles[normID] {
			continue
		}
		usedProfiles[normID] = true
		out.AudioProfiles = append(out.AudioProfiles, ap)
	}

	if out.ActivePageID == "" && len(out.Pages) > 0 {
		out.ActivePageID = out.Pages[0].ID
	}

	return out
}

func uniqueMergedID(rawID, fallback string, used map[string]bool) string {
	id := rawID
	if id == "" {
		id = fallback
	}
	if !used[id] {
		used[id] = true
		return id
	}
	for n := 1; ; n++ {
		candidate := fmt.Sprintf("%s-%d", id, n)
		if !used[candidate] {
			used[candidate] = true
			return candidate
		}
	}
}

func cloneDeck(d Deck) Deck {
	raw, err := json.Marshal(d)
	if err != nil {
		return d
	}
	var cp Deck
	if err := json.Unmarshal(raw, &cp); err != nil {
		return d
	}
	if d.AudioProfiles != nil && cp.AudioProfiles == nil {
		cp.AudioProfiles = []AudioRoutingProfile{}
	}
	return cp
}

func buildOBSBroadcastTemplate() StarterTemplate {
	return StarterTemplate{
		ID:          "obs-broadcast",
		Name:        "OBS Broadcast",
		Category:    "Broadcast",
		Description: "Live studio control surface with stream/record triggers, broadcast audio routing, program mirror, and OBS WebSocket probe.",
		Deck: Deck{
			Version:       1,
			Name:          "OBS Broadcast",
			Theme:         "dark",
			ClockMode:     "dotmatrix",
			Columns:       6,
			Rows:          4,
			ActivePageID:  "obs-live",
			StickyWidgets: []MultiSpanWidget{},
			Expressions: []ExpressionVar{
				{Name: "stream_cpu_warn", Expression: "telemetry.cpu >= 85"},
			},
			Collections: []TriggerCollection{
				{
					ID:      "obs-alerts",
					Name:    "Broadcast Alerts",
					Enabled: true,
					Triggers: []Trigger{
						{
							ID:        "obs-cpu-warn",
							Name:      "Encoder CPU Warning",
							Enabled:   true,
							Event:     "on_metric_threshold",
							Condition: "telemetry.cpu >= 90",
							MaxLoops:  1,
							Actions: []TriggerStep{
								{Kind: "notify", Target: "obs-live", Value: "Encoder CPU >= 90%"},
							},
						},
					},
				},
			},
			ServiceProbes: []ServiceProbe{
				{ID: "obs-ws", Name: "OBS WebSocket", Target: "tcp://127.0.0.1:4455"},
				{ID: "obs-rtmp", Name: "Local RTMP Ingest", Target: "tcp://127.0.0.1:1935"},
			},
			AudioProfiles: DefaultAudioProfiles(),
			Macros: []MacroDef{
				{
					ID:    "obs_stream_mode",
					Label: "STREAM AUDIO",
					Steps: []MacroStep{
						{Kind: "audio", Target: "profile", Args: []string{"stream"}},
						{Kind: "note", Target: "OBS Stream audio profile active"},
					},
				},
				{
					ID:    "obs_call_mode",
					Label: "CALL AUDIO",
					Steps: []MacroStep{
						{Kind: "audio", Target: "profile:call"},
					},
				},
				{
					ID:    "obs_record_marker",
					Label: "REC MARKER",
					Steps: []MacroStep{
						{Kind: "note", Target: "Broadcast chapter marker"},
					},
				},
			},
			AllowlistedMCP: []string{"obs_stream_mode", "obs_call_mode", "obs_record_marker"},
			Pages: []Page{
				{
					ID:      "obs-live",
					Title:   "STUDIO",
					Columns: 6,
					Rows:    4,
					Widgets: []MultiSpanWidget{
						{
							ID:      "obs-clock",
							Type:    "clock",
							Title:   "STUDIO CLOCK",
							Col:     0,
							Row:     0,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeHUDView,
							Config:  map[string]any{"format": "24h", "mode": "dotmatrix"},
						},
						{
							ID:      "obs-btn-stream",
							Type:    "toggle",
							Title:   "STREAM PROF",
							Col:     2,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeAudioWrite,
							Action:  &WidgetAction{Kind: "macro", Target: "obs_stream_mode"},
						},
						{
							ID:      "obs-btn-call",
							Type:    "button",
							Title:   "CALL PROF",
							Col:     3,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeAudioWrite,
							Action:  &WidgetAction{Kind: "macro", Target: "obs_call_mode"},
						},
						{
							ID:      "obs-btn-marker",
							Type:    "button",
							Title:   "MARK SCENE",
							Col:     4,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeMacrosExec,
							Action:  &WidgetAction{Kind: "macro", Target: "obs_record_marker"},
						},
						{
							ID:      "obs-btn-mon",
							Type:    "button",
							Title:   "TELEMETRY",
							Col:     5,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeHUDView,
							Action:  &WidgetAction{Kind: "page", Target: "obs-monitor"},
						},
						{
							ID:      "obs-mirror",
							Type:    "mirror",
							Title:   "PROGRAM FEED",
							Col:     0,
							Row:     1,
							ColSpan: 3,
							RowSpan: 2,
							Scope:   ScopeMirrorView,
						},
						{
							ID:      "obs-mixer",
							Type:    "mixer",
							Title:   "BROADCAST MIXER",
							Col:     3,
							Row:     1,
							ColSpan: 3,
							RowSpan: 2,
							Scope:   ScopeAudioWrite,
						},
						{
							ID:      "obs-fader",
							Type:    "fader",
							Title:   "MASTER GAIN",
							Col:     0,
							Row:     3,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeAudioWrite,
							Action:  &WidgetAction{Kind: "audio", Target: "master"},
						},
						{
							ID:      "obs-media",
							Type:    "media",
							Title:   "INTRO MEDIA",
							Col:     2,
							Row:     3,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeHUDView,
						},
						{
							ID:      "obs-notes",
							Type:    "notes",
							Title:   "RUN OF SHOW",
							Col:     4,
							Row:     3,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeHUDView,
						},
					},
				},
				{
					ID:      "obs-monitor",
					Title:   "ENCODER",
					Columns: 6,
					Rows:    4,
					Widgets: []MultiSpanWidget{
						{
							ID:      "obs-cpu-spark",
							Type:    "sparkline",
							Title:   "CPU ENCODE",
							Col:     0,
							Row:     0,
							ColSpan: 3,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
							Config:  map[string]any{"metric": "cpu", "unit": "%", "maxPoints": 60},
						},
						{
							ID:      "obs-gpu-gauge",
							Type:    "gauge",
							Title:   "GPU LOAD",
							Col:     3,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
							Config:  map[string]any{"metric": "gpu", "unit": "%"},
						},
						{
							ID:      "obs-mem-gauge",
							Type:    "gauge",
							Title:   "MEMORY",
							Col:     4,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
							Config:  map[string]any{"metric": "mem", "unit": "%"},
						},
						{
							ID:      "obs-btn-studio",
							Type:    "button",
							Title:   "STUDIO",
							Col:     5,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeHUDView,
							Action:  &WidgetAction{Kind: "page", Target: "obs-live"},
						},
						{
							ID:      "obs-feed",
							Type:    "feed",
							Title:   "STREAM RADAR",
							Col:     0,
							Row:     1,
							ColSpan: 3,
							RowSpan: 3,
							Scope:   ScopeTelemetryRead,
						},
						{
							ID:      "obs-sensors",
							Type:    "sensors",
							Title:   "THERMALS",
							Col:     3,
							Row:     1,
							ColSpan: 3,
							RowSpan: 3,
							Scope:   ScopeTelemetryRead,
						},
					},
				},
			},
		},
	}
}

func buildKubernetesOpsTemplate() StarterTemplate {
	return StarterTemplate{
		ID:          "kubernetes-ops",
		Name:        "Kubernetes Ops",
		Category:    "Infrastructure",
		Description: "Cluster health radar, node resource gauges, process/sensor diagnostics, incident focus audio, and PTY shell access.",
		Deck: Deck{
			Version:       1,
			Name:          "Kubernetes Ops",
			Theme:         "dark",
			ClockMode:     "mono",
			Columns:       6,
			Rows:          4,
			ActivePageID:  "k8s-cluster",
			StickyWidgets: []MultiSpanWidget{},
			Expressions: []ExpressionVar{
				{Name: "node_mem_pressure", Expression: "telemetry.mem >= 85"},
			},
			Collections: []TriggerCollection{
				{
					ID:      "k8s-node-alerts",
					Name:    "Cluster Node Alerts",
					Enabled: true,
					Triggers: []Trigger{
						{
							ID:        "k8s-high-cpu",
							Name:      "Node CPU Saturation",
							Enabled:   true,
							Event:     "on_metric_threshold",
							Condition: "telemetry.cpu >= 92",
							MaxLoops:  1,
							Actions: []TriggerStep{
								{Kind: "set_tile", Target: "k8s-agent", Value: map[string]any{"state": "blocked", "message": "Node CPU >= 92%", "badge": "LOAD"}},
							},
						},
					},
				},
			},
			ServiceProbes: []ServiceProbe{
				{ID: "k8s-apiserver", Name: "Kube API Healthz", Target: "https://127.0.0.1:6443/healthz"},
				{ID: "k8s-prom", Name: "Prometheus Ready", Target: "http://127.0.0.1:9090/-/healthy"},
			},
			AudioProfiles: DefaultAudioProfiles(),
			Macros: []MacroDef{
				{
					ID:    "k8s_health_note",
					Label: "CLUSTER PING",
					Steps: []MacroStep{
						{Kind: "note", Target: "Cluster health check logged"},
					},
				},
				{
					ID:    "k8s_incident_focus",
					Label: "INCIDENT FOCUS",
					Steps: []MacroStep{
						{Kind: "audio", Target: "profile", Args: []string{"focus"}},
						{Kind: "note", Target: "Incident focus audio enabled"},
					},
				},
			},
			AllowlistedMCP: []string{"k8s_health_note", "k8s_incident_focus"},
			Pages: []Page{
				{
					ID:      "k8s-cluster",
					Title:   "CLUSTER",
					Columns: 6,
					Rows:    4,
					Widgets: []MultiSpanWidget{
						{
							ID:      "k8s-cpu",
							Type:    "sparkline",
							Title:   "NODE CPU",
							Col:     0,
							Row:     0,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
							Config:  map[string]any{"metric": "cpu", "unit": "%", "maxPoints": 60},
						},
						{
							ID:      "k8s-mem",
							Type:    "gauge",
							Title:   "NODE MEM",
							Col:     2,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
							Config:  map[string]any{"metric": "mem", "unit": "%"},
						},
						{
							ID:      "k8s-disk",
							Type:    "gauge",
							Title:   "ETCD DISK",
							Col:     3,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
							Config:  map[string]any{"metric": "disk", "unit": "%"},
						},
						{
							ID:      "k8s-btn-ping",
							Type:    "button",
							Title:   "LOG CHECK",
							Col:     4,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeMacrosExec,
							Action:  &WidgetAction{Kind: "macro", Target: "k8s_health_note"},
						},
						{
							ID:      "k8s-btn-shell",
							Type:    "button",
							Title:   "KUBECTL PTY",
							Col:     5,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeHUDView,
							Action:  &WidgetAction{Kind: "page", Target: "k8s-shell"},
						},
						{
							ID:      "k8s-feed",
							Type:    "feed",
							Title:   "SERVICE RADAR",
							Col:     0,
							Row:     1,
							ColSpan: 3,
							RowSpan: 2,
							Scope:   ScopeTelemetryRead,
						},
						{
							ID:      "k8s-procs",
							Type:    "processes",
							Title:   "WORKLOAD PROCS",
							Col:     3,
							Row:     1,
							ColSpan: 3,
							RowSpan: 2,
							Scope:   ScopeTelemetryRead,
						},
						{
							ID:      "k8s-agent",
							Type:    "agent_status",
							Title:   "OPS AGENT",
							Col:     0,
							Row:     3,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeHUDView,
							Config:  map[string]any{"state": "idle", "message": "Cluster watch ready"},
						},
						{
							ID:      "k8s-sensors",
							Type:    "sensors",
							Title:   "HOST SENSORS",
							Col:     2,
							Row:     3,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
						},
						{
							ID:      "k8s-notes",
							Type:    "notes",
							Title:   "OPS LOG",
							Col:     4,
							Row:     3,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeHUDView,
						},
					},
				},
				{
					ID:      "k8s-shell",
					Title:   "SHELL",
					Columns: 6,
					Rows:    4,
					Widgets: []MultiSpanWidget{
						{
							ID:      "k8s-btn-cluster",
							Type:    "button",
							Title:   "CLUSTER",
							Col:     0,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeHUDView,
							Action:  &WidgetAction{Kind: "page", Target: "k8s-cluster"},
						},
						{
							ID:      "k8s-clock",
							Type:    "clock",
							Title:   "UTC CLOCK",
							Col:     1,
							Row:     0,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeHUDView,
							Config:  map[string]any{"format": "24h", "mode": "mono"},
						},
						{
							ID:      "k8s-btn-focus",
							Type:    "button",
							Title:   "FOCUS AUDIO",
							Col:     3,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeAudioWrite,
							Action:  &WidgetAction{Kind: "macro", Target: "k8s_incident_focus"},
						},
						{
							ID:      "k8s-fader",
							Type:    "fader",
							Title:   "ALERT GAIN",
							Col:     4,
							Row:     0,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeAudioWrite,
							Action:  &WidgetAction{Kind: "audio", Target: "master"},
						},
						{
							ID:      "k8s-term",
							Type:    "terminal",
							Title:   "CLUSTER TERMINAL",
							Col:     0,
							Row:     1,
							ColSpan: 6,
							RowSpan: 3,
							Scope:   ScopeTerminalPTY,
						},
					},
				},
			},
		},
	}
}

func buildAICodingFleetTemplate() StarterTemplate {
	return StarterTemplate{
		ID:          "ai-coding-fleet",
		Name:        "AI Coding Fleet",
		Category:    "Engineering",
		Description: "Multi-agent supervision grid with live telemetry, process monitor, file drop, PTY workspace, and Focus audio preset.",
		Deck: Deck{
			Version:       1,
			Name:          "AI Coding Fleet",
			Theme:         "dark",
			ClockMode:     "dotmatrix",
			Columns:       6,
			Rows:          4,
			ActivePageID:  "fleet-overview",
			StickyWidgets: []MultiSpanWidget{},
			Expressions: []ExpressionVar{
				{Name: "build_cpu_load", Expression: "round(telemetry.cpu, 0) + '%'"},
			},
			Collections: []TriggerCollection{
				{
					ID:      "fleet-alerts",
					Name:    "Fleet Watch",
					Enabled: true,
					Triggers: []Trigger{
						{
							ID:        "fleet-mem-warn",
							Name:      "Fleet Memory Threshold",
							Enabled:   true,
							Event:     "on_metric_threshold",
							Condition: "telemetry.mem >= 92",
							MaxLoops:  1,
							Actions: []TriggerStep{
								{Kind: "notify", Target: "fleet-overview", Value: "Build host memory >= 92%"},
							},
						},
					},
				},
			},
			ServiceProbes: []ServiceProbe{},
			AudioProfiles: DefaultAudioProfiles(),
			Macros: []MacroDef{
				{
					ID:    "fleet_focus_audio",
					Label: "DEEP FOCUS",
					Steps: []MacroStep{
						{Kind: "audio", Target: "profile", Args: []string{"focus"}},
						{Kind: "note", Target: "Deep focus coding mode active"},
					},
				},
			},
			AllowlistedMCP: []string{"fleet_focus_audio"},
			Pages: []Page{
				{
					ID:      "fleet-overview",
					Title:   "AGENTS",
					Columns: 6,
					Rows:    4,
					Widgets: []MultiSpanWidget{
						{
							ID:      "fleet-clock",
							Type:    "clock",
							Title:   "SESSION CLOCK",
							Col:     0,
							Row:     0,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeHUDView,
							Config:  map[string]any{"format": "24h", "mode": "dotmatrix"},
						},
						{
							ID:      "fleet-cpu",
							Type:    "sparkline",
							Title:   "BUILD CPU",
							Col:     2,
							Row:     0,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
							Config:  map[string]any{"metric": "cpu", "unit": "%", "maxPoints": 60},
						},
						{
							ID:      "fleet-mem",
							Type:    "gauge",
							Title:   "RAM",
							Col:     4,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
							Config:  map[string]any{"metric": "mem", "unit": "%"},
						},
						{
							ID:      "fleet-gpu",
							Type:    "gauge",
							Title:   "GPU",
							Col:     5,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
							Config:  map[string]any{"metric": "gpu", "unit": "%"},
						},
						{
							ID:      "agent-1",
							Type:    "agent_status",
							Title:   "AGENT 01",
							Col:     0,
							Row:     1,
							ColSpan: 2,
							RowSpan: 2,
							Scope:   ScopeHUDView,
							Config:  map[string]any{"state": "idle", "message": "Planner ready"},
						},
						{
							ID:      "agent-2",
							Type:    "agent_status",
							Title:   "AGENT 02",
							Col:     2,
							Row:     1,
							ColSpan: 2,
							RowSpan: 2,
							Scope:   ScopeHUDView,
							Config:  map[string]any{"state": "idle", "message": "Implementer ready"},
						},
						{
							ID:      "agent-3",
							Type:    "agent_status",
							Title:   "AGENT 03",
							Col:     4,
							Row:     1,
							ColSpan: 2,
							RowSpan: 2,
							Scope:   ScopeHUDView,
							Config:  map[string]any{"state": "idle", "message": "Verifier ready"},
						},
						{
							ID:      "fleet-btn-focus",
							Type:    "button",
							Title:   "FOCUS AUDIO",
							Col:     0,
							Row:     3,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeAudioWrite,
							Action:  &WidgetAction{Kind: "macro", Target: "fleet_focus_audio"},
						},
						{
							ID:      "fleet-btn-ws",
							Type:    "button",
							Title:   "WORKSPACE",
							Col:     1,
							Row:     3,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeHUDView,
							Action:  &WidgetAction{Kind: "page", Target: "fleet-workspace"},
						},
						{
							ID:      "fleet-procs",
							Type:    "processes",
							Title:   "BUILD PROCS",
							Col:     2,
							Row:     3,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
						},
						{
							ID:      "fleet-notes",
							Type:    "notes",
							Title:   "TASK NOTES",
							Col:     4,
							Row:     3,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeHUDView,
						},
					},
				},
				{
					ID:      "fleet-workspace",
					Title:   "WORKSPACE",
					Columns: 6,
					Rows:    4,
					Widgets: []MultiSpanWidget{
						{
							ID:      "fleet-btn-agents",
							Type:    "button",
							Title:   "AGENTS",
							Col:     0,
							Row:     0,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeHUDView,
							Action:  &WidgetAction{Kind: "page", Target: "fleet-overview"},
						},
						{
							ID:      "fleet-sensors",
							Type:    "sensors",
							Title:   "THERMALS",
							Col:     1,
							Row:     0,
							ColSpan: 3,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
						},
						{
							ID:      "fleet-files",
							Type:    "files",
							Title:   "PATCH DROP",
							Col:     4,
							Row:     0,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeHUDView,
						},
						{
							ID:      "fleet-term",
							Type:    "terminal",
							Title:   "FLEET SHELL",
							Col:     0,
							Row:     1,
							ColSpan: 6,
							RowSpan: 3,
							Scope:   ScopeTerminalPTY,
						},
					},
				},
			},
		},
	}
}

func buildSimRacingTelemetryTemplate() StarterTemplate {
	return StarterTemplate{
		ID:          "sim-racing-telemetry",
		Name:        "Sim Racing Telemetry",
		Category:    "Simulation",
		Description: "High-contrast cockpit telemetry HUD with CPU/GPU sparklines, thermal sensors, audio fader, media, and pit/lap/flag macros.",
		Deck: Deck{
			Version:       1,
			Name:          "Sim Racing Telemetry",
			Theme:         "dark",
			ClockMode:     "dotmatrix",
			Columns:       6,
			Rows:          4,
			ActivePageID:  "sim-hud",
			StickyWidgets: []MultiSpanWidget{},
			Expressions: []ExpressionVar{
				{Name: "gpu_thermal_warn", Expression: "telemetry.gpu >= 90"},
			},
			Collections:   []TriggerCollection{},
			ServiceProbes: []ServiceProbe{},
			AudioProfiles: DefaultAudioProfiles(),
			Macros: []MacroDef{
				{
					ID:    "sim_pit_request",
					Label: "BOX / PIT",
					Steps: []MacroStep{
						{Kind: "note", Target: "Pit stop requested"},
					},
				},
				{
					ID:    "sim_lap_mark",
					Label: "LAP MARK",
					Steps: []MacroStep{
						{Kind: "note", Target: "Lap telemetry split marked"},
					},
				},
				{
					ID:    "sim_yellow_flag",
					Label: "CAUTION / FOCUS",
					Steps: []MacroStep{
						{Kind: "audio", Target: "profile:focus"},
						{Kind: "note", Target: "Yellow flag caution active"},
					},
				},
			},
			AllowlistedMCP: []string{"sim_pit_request", "sim_lap_mark", "sim_yellow_flag"},
			Pages: []Page{
				{
					ID:      "sim-hud",
					Title:   "TELEMETRY",
					Columns: 6,
					Rows:    4,
					Widgets: []MultiSpanWidget{
						{
							ID:      "sim-clock",
							Type:    "clock",
							Title:   "STINT CLOCK",
							Col:     0,
							Row:     0,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeHUDView,
							Config:  map[string]any{"format": "24h", "mode": "dotmatrix"},
						},
						{
							ID:      "sim-cpu-spark",
							Type:    "sparkline",
							Title:   "PHYSICS CPU",
							Col:     2,
							Row:     0,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
							Config:  map[string]any{"metric": "cpu", "unit": "%", "maxPoints": 60},
						},
						{
							ID:      "sim-gpu-spark",
							Type:    "sparkline",
							Title:   "FRAME GPU",
							Col:     4,
							Row:     0,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
							Config:  map[string]any{"metric": "gpu", "unit": "%", "maxPoints": 60},
						},
						{
							ID:      "sim-mem-gauge",
							Type:    "gauge",
							Title:   "MEM",
							Col:     0,
							Row:     1,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
							Config:  map[string]any{"metric": "mem", "unit": "%"},
						},
						{
							ID:      "sim-gpu-gauge",
							Type:    "gauge",
							Title:   "GPU",
							Col:     1,
							Row:     1,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeTelemetryRead,
							Config:  map[string]any{"metric": "gpu", "unit": "%"},
						},
						{
							ID:      "sim-sensors",
							Type:    "sensors",
							Title:   "RIG THERMALS",
							Col:     2,
							Row:     1,
							ColSpan: 2,
							RowSpan: 2,
							Scope:   ScopeTelemetryRead,
						},
						{
							ID:      "sim-btn-pit",
							Type:    "button",
							Title:   "BOX / PIT",
							Col:     4,
							Row:     1,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeMacrosExec,
							Action:  &WidgetAction{Kind: "macro", Target: "sim_pit_request"},
						},
						{
							ID:      "sim-btn-lap",
							Type:    "button",
							Title:   "LAP MARK",
							Col:     5,
							Row:     1,
							ColSpan: 1,
							RowSpan: 1,
							Scope:   ScopeMacrosExec,
							Action:  &WidgetAction{Kind: "macro", Target: "sim_lap_mark"},
						},
						{
							ID:      "sim-fader",
							Type:    "fader",
							Title:   "SPOTTER VOL",
							Col:     0,
							Row:     2,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeAudioWrite,
							Action:  &WidgetAction{Kind: "audio", Target: "master"},
						},
						{
							ID:      "sim-btn-flag",
							Type:    "toggle",
							Title:   "YELLOW FLAG",
							Col:     4,
							Row:     2,
							ColSpan: 2,
							RowSpan: 1,
							Scope:   ScopeMacrosExec,
							Action:  &WidgetAction{Kind: "macro", Target: "sim_yellow_flag"},
						},
						{
							ID:      "sim-media",
							Type:    "media",
							Title:   "RACE RADIO",
							Col:     0,
							Row:     3,
							ColSpan: 3,
							RowSpan: 1,
							Scope:   ScopeHUDView,
						},
						{
							ID:      "sim-notes",
							Type:    "notes",
							Title:   "SETUP NOTES",
							Col:     3,
							Row:     3,
							ColSpan: 3,
							RowSpan: 1,
							Scope:   ScopeHUDView,
						},
					},
				},
			},
		},
	}
}
