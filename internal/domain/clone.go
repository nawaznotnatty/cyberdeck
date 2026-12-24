package domain

// CloneDeck performs a structural deep copy of d without JSON marshaling round-trips.
func CloneDeck(d Deck) Deck {
	cp := d
	cp.Folders = cloneSlice(d.Folders)
	cp.AllowlistedMCP = cloneSlice(d.AllowlistedMCP)
	cp.ServiceProbes = cloneSlice(d.ServiceProbes)
	cp.FleetHosts = cloneSlice(d.FleetHosts)
	cp.Expressions = cloneSlice(d.Expressions)

	if d.StickyWidgets != nil {
		cp.StickyWidgets = make([]MultiSpanWidget, len(d.StickyWidgets))
		for i, w := range d.StickyWidgets {
			cp.StickyWidgets[i] = cloneWidget(w)
		}
	}
	if d.Pages != nil {
		cp.Pages = make([]Page, len(d.Pages))
		for i, p := range d.Pages {
			pc := p
			if p.Widgets != nil {
				pc.Widgets = make([]MultiSpanWidget, len(p.Widgets))
				for j, w := range p.Widgets {
					pc.Widgets[j] = cloneWidget(w)
				}
			}
			cp.Pages[i] = pc
		}
	}
	if d.Collections != nil {
		cp.Collections = make([]TriggerCollection, len(d.Collections))
		for i, c := range d.Collections {
			cc := c
			if c.Triggers != nil {
				cc.Triggers = make([]Trigger, len(c.Triggers))
				for j, tr := range c.Triggers {
					tc := tr
					if tr.Actions != nil {
						tc.Actions = make([]TriggerStep, len(tr.Actions))
						for k, a := range tr.Actions {
							ac := a
							ac.Value = cloneAny(a.Value)
							ac.Params = cloneAnyMap(a.Params)
							tc.Actions[k] = ac
						}
					}
					cc.Triggers[j] = tc
				}
			}
			cp.Collections[i] = cc
		}
	}
	if d.Macros != nil {
		cp.Macros = make([]MacroDef, len(d.Macros))
		for i, m := range d.Macros {
			mc := m
			mc.Args = cloneSlice(m.Args)
			if m.Steps != nil {
				mc.Steps = make([]MacroStep, len(m.Steps))
				for j, s := range m.Steps {
					sc := s
					sc.Args = cloneSlice(s.Args)
					mc.Steps[j] = sc
				}
			}
			cp.Macros[i] = mc
		}
	}
	if d.AudioProfiles != nil {
		cp.AudioProfiles = make([]AudioRoutingProfile, len(d.AudioProfiles))
		for i, ap := range d.AudioProfiles {
			apc := ap
			apc.Apps = cloneSlice(ap.Apps)
			cp.AudioProfiles[i] = apc
		}
	}
	if d.ThemePack != nil {
		tp := *d.ThemePack
		cp.ThemePack = &tp
	}
	if d.Snippets != nil {
		cp.Snippets = make([]SnippetDef, len(d.Snippets))
		for i, s := range d.Snippets {
			sc := s
			sc.Tags = cloneSlice(s.Tags)
			cp.Snippets[i] = sc
		}
	}
	if d.Calendar != nil {
		cal := *d.Calendar
		cal.ICSPaths = cloneSlice(d.Calendar.ICSPaths)
		cp.Calendar = &cal
	}
	if d.Integrations != nil {
		ic := &IntegrationConfig{}
		if d.Integrations.OBS != nil {
			obs := *d.Integrations.OBS
			ic.OBS = &obs
		}
		if d.Integrations.MQTT != nil {
			mq := *d.Integrations.MQTT
			mq.Scenes = cloneSlice(d.Integrations.MQTT.Scenes)
			ic.MQTT = &mq
		}
		cp.Integrations = ic
	}
	return cp
}

func cloneWidget(w MultiSpanWidget) MultiSpanWidget {
	wc := w
	wc.Config = cloneAnyMap(w.Config)
	wc.LocalVars = cloneAnyMap(w.LocalVars)
	wc.Feedbacks = cloneSlice(w.Feedbacks)
	if w.Action != nil {
		ac := *w.Action
		ac.Params = cloneAnyMap(w.Action.Params)
		wc.Action = &ac
	}
	if w.ProfileOverrides != nil {
		wc.ProfileOverrides = make(map[string]GridPlacement, len(w.ProfileOverrides))
		for k, v := range w.ProfileOverrides {
			wc.ProfileOverrides[k] = v
		}
	}
	return wc
}

func cloneSlice[T any](in []T) []T {
	if in == nil {
		return nil
	}
	out := make([]T, len(in))
	copy(out, in)
	return out
}

func cloneAnyMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = cloneAny(v)
	}
	return out
}

func cloneAny(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneAnyMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = cloneAny(item)
		}
		return out
	case []string:
		return cloneSlice(x)
	case []int:
		return cloneSlice(x)
	case []float64:
		return cloneSlice(x)
	case []bool:
		return cloneSlice(x)
	case []byte:
		return cloneSlice(x)
	default:
		return v
	}
}
