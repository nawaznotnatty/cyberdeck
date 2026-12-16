package store

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestExportBackupCreatesSnapshotAndPrunes(t *testing.T) {
	dir := t.TempDir()

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	if err := s.SetRetainedBackups(2); err != nil {
		t.Fatalf("SetRetainedBackups returned error: %v", err)
	}

	var created []string
	for i := 0; i < 5; i++ {
		path, err := s.ExportBackup()
		if err != nil {
			t.Fatalf("ExportBackup returned error: %v", err)
		}
		created = append(created, path)
	}

	backups, err := s.ListBackups()
	if err != nil {
		t.Fatalf("ListBackups returned error: %v", err)
	}
	if len(backups) != 2 {
		t.Fatalf("expected 2 retained backups, got %d: %v", len(backups), backups)
	}
	if !sort.StringsAreSorted(backups) {
		t.Fatalf("expected sorted backups, got %v", backups)
	}

	entries, err := os.ReadDir(filepath.Join(dir, backupsDirName))
	if err != nil {
		t.Fatalf("ReadDir returned error: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 backup directories on disk, got %d", len(entries))
	}

	for _, name := range []string{configFileName, deckFileName, pairingFileName} {
		if _, err := os.Stat(filepath.Join(backups[0], name)); err != nil {
			t.Fatalf("expected backup to contain %s: %v", name, err)
		}
	}
}

func TestExportBackupSnapshotContentMatchesState(t *testing.T) {
	dir := t.TempDir()

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	if err := s.UpdateConfig(func(c *Config) error {
		c.DeckName = "Snapshot"
		return nil
	}); err != nil {
		t.Fatalf("UpdateConfig returned error: %v", err)
	}

	path, err := s.ExportBackup()
	if err != nil {
		t.Fatalf("ExportBackup returned error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(path, configFileName))
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	if !strings.Contains(string(data), "Snapshot") {
		t.Fatalf("backup config missing updated value: %s", data)
	}
}

func TestRestoreBackupRestoresPriorState(t *testing.T) {
	dir := t.TempDir()

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	if err := s.UpdateConfig(func(c *Config) error {
		c.DeckName = "Original"
		return nil
	}); err != nil {
		t.Fatalf("UpdateConfig returned error: %v", err)
	}

	backupPath, err := s.ExportBackup()
	if err != nil {
		t.Fatalf("ExportBackup returned error: %v", err)
	}

	if err := s.UpdateConfig(func(c *Config) error {
		c.DeckName = "Modified"
		return nil
	}); err != nil {
		t.Fatalf("UpdateConfig returned error: %v", err)
	}
	if s.Config().DeckName != "Modified" {
		t.Fatalf("expected config to be modified, got %q", s.Config().DeckName)
	}

	if err := s.RestoreBackup(backupPath); err != nil {
		t.Fatalf("RestoreBackup returned error: %v", err)
	}
	if got := s.Config().DeckName; got != "Original" {
		t.Fatalf("expected restored config, got %q", got)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen returned error: %v", err)
	}
	if got := reopened.Config().DeckName; got != "Original" {
		t.Fatalf("expected restored config on disk, got %q", got)
	}
}

func TestRestoreBackupRejectsInvalidBackup(t *testing.T) {
	dir := t.TempDir()

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}

	invalid := filepath.Join(t.TempDir(), "backup")
	if err := os.MkdirAll(invalid, 0o700); err != nil {
		t.Fatalf("MkdirAll returned error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(invalid, configFileName), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("WriteFile returned error: %v", err)
	}

	if err := s.RestoreBackup(invalid); err == nil {
		t.Fatal("RestoreBackup expected error for malformed backup")
	}
	if s.Config().AdminBind != "127.0.0.1:8444" {
		t.Fatalf("failed restore mutated state: got %+v", s.Config())
	}
}

func TestRestoreBackupMissingPath(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}

	if err := s.RestoreBackup(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("RestoreBackup expected error for missing backup")
	}
	if err := s.RestoreBackup(""); err == nil {
		t.Fatal("RestoreBackup expected error for empty path")
	}
}

func TestListBackupsEmptyWhenNoneExist(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}

	backups, err := s.ListBackups()
	if err != nil {
		t.Fatalf("ListBackups returned error: %v", err)
	}
	if len(backups) != 0 {
		t.Fatalf("expected no backups, got %v", backups)
	}
}

func TestSetRetainedBackupsRejectsNegative(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}

	if err := s.SetRetainedBackups(-1); err == nil {
		t.Fatal("SetRetainedBackups expected error for negative retention")
	}
}

func TestExportBackupFailureLeavesStateIntact(t *testing.T) {
	dir := t.TempDir()

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}

	// A file (not a directory) named "backups" makes backup export fail.
	if err := os.WriteFile(filepath.Join(dir, backupsDirName), []byte("blocker"), 0o600); err != nil {
		t.Fatalf("WriteFile returned error: %v", err)
	}

	if _, err := s.ExportBackup(); err == nil {
		t.Fatal("ExportBackup expected error when backups path is blocked")
	}
	if s.Config().AdminBind != "127.0.0.1:8444" {
		t.Fatalf("failed export mutated state: got %+v", s.Config())
	}
}
