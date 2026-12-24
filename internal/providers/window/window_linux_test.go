//go:build linux

package window

import (
	"context"
	"testing"
)

func TestFindSwayFocused(t *testing.T) {
	t.Parallel()
	tree := []byte(`{
		"nodes": [
			{"app_id": "term", "name": "Shell", "focused": false},
			{"floating_nodes": [{"app_id": "code", "name": "main.go", "focused": true}]}
		]
	}`)
	got := findSwayFocused(tree)
	if got.AppID != "code" || got.Title != "main.go" {
		t.Fatalf("findSwayFocused = %+v, want code/main.go", got)
	}
	if empty := findSwayFocused([]byte(`{invalid`)); empty.AppID != "" {
		t.Fatalf("expected empty on invalid JSON, got %+v", empty)
	}
}

func TestFocusWindowRejectsInjection(t *testing.T) {
	t.Parallel()
	p := &Provider{backend: "sway-ipc"}
	for _, bad := range []string{`foo"] ; exec id #`, "a\nb", "bad$cmd", ""} {
		if err := p.FocusWindow(context.Background(), bad); err == nil {
			t.Errorf("expected FocusWindow(%q) to reject invalid appID", bad)
		}
	}
}

func TestSwitchWorkspaceRejectsInjection(t *testing.T) {
	t.Parallel()
	p := &Provider{backend: "sway-ipc"}
	for _, bad := range []string{"1; exec id", "-1", "1 2", "ws$(id)", "a\nb", ""} {
		if err := p.SwitchWorkspace(context.Background(), bad); err == nil {
			t.Errorf("expected SwitchWorkspace(%q) to reject invalid target", bad)
		}
	}
	for _, ok := range []string{"1", "next", "prev", "special:scratch", "dev+ops"} {
		if !isSafeWorkspaceTarget(ok) {
			t.Errorf("expected workspace target %q to be allowed", ok)
		}
	}
}
