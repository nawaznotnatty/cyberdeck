package transport

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFirmwareStoreUploadResolveAndLifecycle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	fw, err := NewFirmwareStore(dir, nil)
	if err != nil {
		t.Fatalf("NewFirmwareStore: %v", err)
	}
	if cfg, rel := fw.Status(); cfg || rel != nil {
		t.Fatalf("expected unconfigured initial store, got cfg=%v rel=%+v", cfg, rel)
	}

	payload1 := []byte("TRMNL-FIRMWARE-V1-BINARY")
	sum1 := sha256.Sum256(payload1)
	sha1 := hex.EncodeToString(sum1[:])

	rel1, err := fw.SaveUpload("trmnl-v1.bin", "1.0.1", strings.ToUpper(sha1), true, false, payload1)
	if err != nil {
		t.Fatalf("SaveUpload v1: %v", err)
	}
	if rel1.Version != "1.0.1" || rel1.Filename != "trmnl-v1.bin" || rel1.SHA256 != sha1 || rel1.Size != int64(len(payload1)) {
		t.Fatalf("unexpected release1: %+v", rel1)
	}

	// Verify 0600 file permissions inside <stateDir>/firmware.
	binPath, resolvedRel, err := fw.ResolveBinary("trmnl-v1.bin", sha1)
	if err != nil {
		t.Fatalf("ResolveBinary: %v", err)
	}
	if resolvedRel.Version != "1.0.1" {
		t.Fatalf("unexpected resolved release: %+v", resolvedRel)
	}
	fi, err := os.Stat(binPath)
	if err != nil {
		t.Fatalf("stat firmware binary: %v", err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perms, got %v", fi.Mode().Perm())
	}

	// Checksum mismatch on ResolveBinary.
	if _, _, err := fw.ResolveBinary("trmnl-v1.bin", strings.Repeat("0", 64)); !errors.Is(err, ErrFirmwareChecksumMismatch) {
		t.Fatalf("expected ErrFirmwareChecksumMismatch, got %v", err)
	}

	// DisplayMetadata checks.
	meta := fw.DisplayMetadata("")
	if !meta.UpdateFirmware || meta.ResetFirmware || meta.FirmwareURL != "/api/v1/display/firmware/trmnl-v1.bin" || meta.FirmwareVersion != "1.0.1" {
		t.Fatalf("unexpected DisplayMetadata: %+v", meta)
	}
	metaSame := fw.DisplayMetadata("1.0.1")
	if metaSame.UpdateFirmware || metaSame.FirmwareURL != "" {
		t.Fatalf("expected update_firmware=false when client matches version, got %+v", metaSame)
	}

	// Upload v2 with a different .ota filename -> persists v2 and deletes v1 ONLY after success.
	payload2 := []byte("TRMNL-FIRMWARE-V2-OTA-IMAGE")
	rel2, err := fw.SaveUpload("trmnl-v2.ota", "1.0.2", "", true, true, payload2)
	if err != nil {
		t.Fatalf("SaveUpload v2: %v", err)
	}
	if rel2.Filename != "trmnl-v2.ota" || !rel2.ResetFirmware {
		t.Fatalf("unexpected rel2: %+v", rel2)
	}
	if _, err := os.Stat(filepath.Join(fw.Dir(), "trmnl-v1.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected stale trmnl-v1.bin to be removed after v2 persist, err=%v", err)
	}
	if _, _, err := fw.ResolveBinary("trmnl-v2.ota", ""); err != nil {
		t.Fatalf("expected trmnl-v2.ota to resolve, err=%v", err)
	}

	// Reload from disk in a fresh FirmwareStore instance.
	fwReloaded, err := NewFirmwareStore(dir, nil)
	if err != nil {
		t.Fatalf("reload NewFirmwareStore: %v", err)
	}
	cfg, gotRel := fwReloaded.Status()
	if !cfg || gotRel == nil || gotRel.Version != "1.0.2" || gotRel.SHA256 != rel2.SHA256 {
		t.Fatalf("reloaded release mismatch: cfg=%v rel=%+v", cfg, gotRel)
	}

	// SetState toggles flags & version atomically.
	updated, err := fwReloaded.SetState(false, false, "1.0.3")
	if err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if updated.UpdateFirmware || updated.ResetFirmware || updated.Version != "1.0.3" {
		t.Fatalf("unexpected updated state: %+v", updated)
	}

	// Clear / Delete removes binary & manifest.
	if err := fwReloaded.Delete(); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if cfg, rel := fwReloaded.Status(); cfg || rel != nil {
		t.Fatalf("expected empty status after Delete, got cfg=%v rel=%+v", cfg, rel)
	}
	if _, err := os.Stat(filepath.Join(fw.Dir(), "trmnl-v2.ota")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected trmnl-v2.ota deleted, err=%v", err)
	}
}

func TestFirmwareStoreValidationErrors(t *testing.T) {
	t.Parallel()
	fw, err := NewFirmwareStore(t.TempDir(), nil)
	if err != nil {
		t.Fatalf("NewFirmwareStore: %v", err)
	}

	// Seed a valid release first to confirm failed uploads do NOT clobber it.
	validPayload := []byte("VALID-FIRMWARE")
	validRel, err := fw.SaveUpload("good.bin", "1.0.0", "", true, false, validPayload)
	if err != nil {
		t.Fatalf("seed SaveUpload: %v", err)
	}

	cases := []struct {
		name     string
		filename string
		version  string
		sha256   string
		data     []byte
		wantErr  error
	}{
		{name: "empty_version", filename: "bad.bin", version: "  ", data: []byte("abc"), wantErr: ErrFirmwareInvalidVersion},
		{name: "wrong_extension", filename: "bad.exe", version: "1.1.0", data: []byte("abc"), wantErr: ErrFirmwareInvalidFilename},
		{name: "manifest_name_rejected", filename: "manifest.json", version: "1.1.0", data: []byte("abc"), wantErr: ErrFirmwareInvalidFilename},
		{name: "path_traversal", filename: "../evil.bin", version: "1.1.0", data: []byte("abc"), wantErr: ErrFirmwareInvalidFilename},
		{name: "slash_in_name", filename: "sub/evil.bin", version: "1.1.0", data: []byte("abc"), wantErr: ErrFirmwareInvalidFilename},
		{name: "dotfile", filename: ".hidden.bin", version: "1.1.0", data: []byte("abc"), wantErr: ErrFirmwareInvalidFilename},
		{name: "empty_data", filename: "empty.bin", version: "1.1.0", data: nil, wantErr: ErrFirmwareEmpty},
		{name: "oversized", filename: "big.bin", version: "1.1.0", data: make([]byte, MaxFirmwareBytes+1), wantErr: ErrFirmwareTooLarge},
		{name: "checksum_mismatch", filename: "badsum.bin", version: "1.1.0", sha256: strings.Repeat("a", 64), data: []byte("abc"), wantErr: ErrFirmwareChecksumMismatch},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			if _, err := fw.SaveUpload(tc.filename, tc.version, tc.sha256, true, false, tc.data); !errors.Is(err, tc.wantErr) {
				t.Fatalf("SaveUpload(%s) err=%v, want %v", tc.name, err, tc.wantErr)
			}
		})
	}

	// Verify prior valid release is completely intact after all rejected uploads.
	got, ok := fw.Release()
	if !ok || got.SHA256 != validRel.SHA256 || got.Filename != "good.bin" {
		t.Fatalf("prior valid release was altered: ok=%v got=%+v", ok, got)
	}
}

func TestFirmwareStoreLoadDiscardsMissingOrCorruptBinary(t *testing.T) {
	t.Parallel()

	t.Run("missing_binary_on_load", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		fw, err := NewFirmwareStore(dir, nil)
		if err != nil {
			t.Fatalf("NewFirmwareStore: %v", err)
		}
		if _, err := fw.SaveUpload("missing.bin", "2.0.0", "", true, false, []byte("firmware-data")); err != nil {
			t.Fatalf("SaveUpload: %v", err)
		}
		if err := os.Remove(filepath.Join(fw.Dir(), "missing.bin")); err != nil {
			t.Fatalf("remove bin: %v", err)
		}

		fw2, err := NewFirmwareStore(dir, nil)
		if err != nil {
			t.Fatalf("reload NewFirmwareStore: %v", err)
		}
		if meta := fw2.DisplayMetadata(""); meta.UpdateFirmware || meta.FirmwareURL != "" {
			t.Fatalf("expected update_firmware=false when binary missing, got %+v", meta)
		}
		if cfg, rel := fw2.Status(); cfg || rel != nil {
			t.Fatalf("expected broken release discarded on Load, got cfg=%v rel=%+v", cfg, rel)
		}
	})

	t.Run("tampered_binary_on_load", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		fw, err := NewFirmwareStore(dir, nil)
		if err != nil {
			t.Fatalf("NewFirmwareStore: %v", err)
		}
		if _, err := fw.SaveUpload("tamper.ota", "2.0.1", "", true, false, []byte("ORIGINAL-BYTES")); err != nil {
			t.Fatalf("SaveUpload: %v", err)
		}
		// Same length, different content.
		if err := os.WriteFile(filepath.Join(fw.Dir(), "tamper.ota"), []byte("TAMPERED-BYTES"), 0o600); err != nil {
			t.Fatalf("overwrite bin: %v", err)
		}

		// Direct ResolveBinary must fail immediately even before reload.
		if _, _, err := fw.ResolveBinary("tamper.ota", ""); !errors.Is(err, ErrFirmwareChecksumMismatch) {
			t.Fatalf("expected ErrFirmwareChecksumMismatch on tampered binary, got %v", err)
		}

		// Fresh Load() must discard broken release state and not advertise update_firmware=true.
		fw2, err := NewFirmwareStore(dir, nil)
		if err != nil {
			t.Fatalf("reload NewFirmwareStore: %v", err)
		}
		if meta := fw2.DisplayMetadata(""); meta.UpdateFirmware || meta.FirmwareURL != "" {
			t.Fatalf("expected update_firmware=false when binary tampered, got %+v", meta)
		}
		if cfg, _ := fw2.Status(); cfg {
			t.Fatal("expected broken release discarded on Load")
		}
	})

	t.Run("set_state_requires_binary_for_update", func(t *testing.T) {
		t.Parallel()
		fw, err := NewFirmwareStore(t.TempDir(), nil)
		if err != nil {
			t.Fatalf("NewFirmwareStore: %v", err)
		}
		if _, err := fw.SetState(true, false, "1.0.0"); !errors.Is(err, ErrFirmwareNotFound) {
			t.Fatalf("expected ErrFirmwareNotFound when enabling update without binary, got %v", err)
		}
	})
}
