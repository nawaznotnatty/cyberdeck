package telemetry

import (
	"errors"
	"testing"
)

func TestValidateNoRing0(t *testing.T) {
	t.Parallel()
	if err := ValidateNoRing0([]string{"kernel32.dll", "user32.dll", "iphlpapi.dll", "ole32.dll"}); err != nil {
		t.Fatalf("ValidateNoRing0 rejected clean user-mode modules: %v", err)
	}

	badModules := []string{
		"Win" + "Ring0x64.sys",
		"Win" + "Ring0.sys",
		"inpoutx64.dll",
		"RTCore64.sys",
		"ENEIO64.sys",
		"MsIo64.sys",
		"AsusGIO2.sys",
	}
	for _, mod := range badModules {
		mod := mod
		t.Run(mod, func(t *testing.T) {
			t.Parallel()
			err := ValidateNoRing0([]string{"ntdll.dll", mod})
			if err == nil {
				t.Fatalf("ValidateNoRing0 failed to reject forbidden module %q", mod)
			}
			var r0 ErrRing0Detected
			if !errors.As(err, &r0) {
				t.Fatalf("expected ErrRing0Detected, got %T (%v)", err, err)
			}
			if r0.Module != mod {
				t.Fatalf("ErrRing0Detected.Module = %q, want %q", r0.Module, mod)
			}
		})
	}
}
