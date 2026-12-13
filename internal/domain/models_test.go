package domain

import (
	"encoding/json"
	"testing"
	"time"
)

func TestDomainModelSerialization(t *testing.T) {
	deck := Deck{
		ID:         "deck_main",
		Name:       "Primary Console",
		ActivePage: "page_ops",
		Pages: []Page{
			{
				ID:       "page_ops",
				Title:    "Operations",
				GridCols: 8,
				GridRows: 4,
				Widgets: []MultiSpanWidget{
					{
						ID:         "cpu_tile",
						Title:      "Host CPU",
						Coord:      Coordinate{Col: 0, Row: 0},
						Span:       Span{Cols: 2, Rows: 1},
						Sticky:     false,
						WidgetType: "gauge",
						LocalVars: map[string]interface{}{
							"cpu_usage": 45.2,
						},
						FeedbackBindings: []Feedback{
							{
								Mode:           "advanced",
								TargetProperty: "color",
								Expr: Expression{
									Source: "cpu_usage > 80 ? 'red' : 'green'",
								},
								Style: map[string]string{
									"text_align": "center",
									"font_size":  "12px",
								},
							},
						},
						Actions: []WidgetAction{
							{
								Type:   "on_press",
								Action: "ops.focus",
								Params: map[string]interface{}{"panel": "cpu"},
							},
						},
						Triggers: []Trigger{
							{
								Event:  "on_press",
								Action: "ops.focus",
								Params: map[string]interface{}{"panel": "cpu"},
							},
						},
					},
				},
			},
		},
	}

	data, err := json.Marshal(deck)
	if err != nil {
		t.Fatalf("failed to marshal Deck: %v", err)
	}

	var decoded Deck
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("failed to unmarshal Deck: %v", err)
	}

	if decoded.ID != deck.ID || len(decoded.Pages) != 1 {
		t.Errorf("decoded Deck did not match original: %+v", decoded)
	}
}

func TestDeviceScopeValidation(t *testing.T) {
	device := Device{
		DeviceID:      "dev_123",
		DeviceName:    "Tablet Satellite",
		PublicKey:     "pub_ed25519_key",
		GrantedScopes: []Scope{ScopeHUDView, ScopeTelemetryRead},
		PinnedAt:      time.Now(),
		LastSeenAt:    time.Now(),
		ClientTier:    "modern",
		Fingerprint:   "abc123",
		IsOwner:       false,
	}

	for _, s := range device.GrantedScopes {
		if _, ok := ValidScopes[s]; !ok {
			t.Errorf("expected scope %s to be in ValidScopes", s)
		}
	}
}

func TestCanonicalScopes(t *testing.T) {
	expectedScopes := []Scope{
		ScopeHUDView,
		ScopeTelemetryRead,
		ScopeMacrosExec,
		ScopeAudioWrite,
		ScopeInputPointer,
		ScopeInputKeyboard,
		ScopeMirrorView,
		ScopeTerminalPTY,
		ScopeOpsAdmin,
	}

	if len(ValidScopes) != len(expectedScopes) {
		t.Errorf("expected %d valid scopes, got %d", len(expectedScopes), len(ValidScopes))
	}

	for _, s := range expectedScopes {
		if _, ok := ValidScopes[s]; !ok {
			t.Errorf("expected scope %s to be in ValidScopes", s)
		}
	}
}

func TestDefaultNonOwnerScopes(t *testing.T) {
	if len(DefaultNonOwnerScopes) != 2 {
		t.Errorf("expected 2 default non-owner scopes, got %d", len(DefaultNonOwnerScopes))
	}

	if DefaultNonOwnerScopes[0] != ScopeHUDView {
		t.Errorf("expected first default scope to be %s, got %s", ScopeHUDView, DefaultNonOwnerScopes[0])
	}

	if DefaultNonOwnerScopes[1] != ScopeTelemetryRead {
		t.Errorf("expected second default scope to be %s, got %s", ScopeTelemetryRead, DefaultNonOwnerScopes[1])
	}
}

func TestFeedbackSerialization(t *testing.T) {
	feedback := Feedback{
		Mode:           "advanced",
		TargetProperty: "color",
		Expr:           Expression{Source: "cpu > 80 ? 'red' : 'green'"},
		Style:          map[string]string{"text_align": "center"},
	}

	data, err := json.Marshal(feedback)
	if err != nil {
		t.Fatalf("failed to marshal Feedback: %v", err)
	}

	var decoded Feedback
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("failed to unmarshal Feedback: %v", err)
	}

	if decoded.Mode != feedback.Mode {
		t.Errorf("expected mode %s, got %s", feedback.Mode, decoded.Mode)
	}
	if decoded.TargetProperty != feedback.TargetProperty {
		t.Errorf("expected target_property %s, got %s", feedback.TargetProperty, decoded.TargetProperty)
	}
}

func TestDeviceSerialization(t *testing.T) {
	now := time.Now()
	device := Device{
		DeviceID:      "dev_123",
		DeviceName:    "Test Device",
		PublicKey:     "pubkey_test",
		GrantedScopes: []Scope{ScopeHUDView, ScopeTelemetryRead},
		PinnedAt:      now,
		LastSeenAt:    now,
		ClientTier:    "legacy",
		Fingerprint:   "fingerprint_abc",
		IsOwner:       false,
	}

	data, err := json.Marshal(device)
	if err != nil {
		t.Fatalf("failed to marshal Device: %v", err)
	}

	var decoded Device
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("failed to unmarshal Device: %v", err)
	}

	if decoded.Fingerprint != "fingerprint_abc" {
		t.Errorf("expected fingerprint %s, got %s", "fingerprint_abc", decoded.Fingerprint)
	}
	if decoded.IsOwner != false {
		t.Errorf("expected is_owner to be false, got %v", decoded.IsOwner)
	}
}

func TestWidgetActionSerialization(t *testing.T) {
	action := WidgetAction{
		Type:   "on_press",
		Action: "ops.execute",
		Params: map[string]interface{}{"cmd": "reboot"},
	}

	data, err := json.Marshal(action)
	if err != nil {
		t.Fatalf("failed to marshal WidgetAction: %v", err)
	}

	var decoded WidgetAction
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("failed to unmarshal WidgetAction: %v", err)
	}

	if decoded.Type != "on_press" {
		t.Errorf("expected type on_press, got %s", decoded.Type)
	}
	if decoded.Action != "ops.execute" {
		t.Errorf("expected action ops.execute, got %s", decoded.Action)
	}
}

func TestAutomationTriggerSerialization(t *testing.T) {
	trigger := AutomationTrigger{
		ID:      "trigger_001",
		Event:   "cpu_high",
		Action:  "alert.notify",
		Params:  map[string]interface{}{"level": "warning"},
		Enabled: true,
	}

	data, err := json.Marshal(trigger)
	if err != nil {
		t.Fatalf("failed to marshal AutomationTrigger: %v", err)
	}

	var decoded AutomationTrigger
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("failed to unmarshal AutomationTrigger: %v", err)
	}

	if decoded.ID != "trigger_001" {
		t.Errorf("expected id trigger_001, got %s", decoded.ID)
	}
}
