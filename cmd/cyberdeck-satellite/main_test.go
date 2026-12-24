package main

import (
	"context"
	"encoding/binary"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestDNSSinkholeAndSysfs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bl := filepath.Join(dir, "block.txt")
	_ = os.WriteFile(bl, []byte("# comment\n0.0.0.0 ads.example.com alias.example.com # inline comment\n127.0.0.1 metrics.test # trailing\ntracker.test\n"), 0o600)

	sh, err := NewDNSSinkhole(bl, "1.1.1.1:53")
	if err != nil {
		t.Fatalf("NewDNSSinkhole: %v", err)
	}
	if !sh.IsBlocked("ads.example.com") || !sh.IsBlocked("alias.example.com") || !sh.IsBlocked("metrics.test") || !sh.IsBlocked("sub.tracker.test.") {
		t.Fatal("expected blocked domains to match")
	}
	if sh.IsBlocked("comment") || sh.IsBlocked("inline") || sh.IsBlocked("trailing") || sh.IsBlocked("cyberdeck.local") {
		t.Fatal("unexpected block of comment word or allowed domain")
	}

	// Build query packet for "ads.example.com" with bogus counts to ensure NXDOMAIN zeroes them.
	q := []byte{
		0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x02, 0x00, 0x01, 0x00, 0x01,
		3, 'a', 'd', 's', 7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 3, 'c', 'o', 'm', 0,
		0x00, 0x01, 0x00, 0x01,
	}
	if got := ParseDNSQuestionName(q); got != "ads.example.com" {
		t.Fatalf("ParseDNSQuestionName = %q", got)
	}
	// Reject non-query (QR=1), QDCOUNT!=1, and compression pointers.
	respPkt := append([]byte(nil), q...)
	respPkt[2] |= 0x80
	if got := ParseDNSQuestionName(respPkt); got != "" {
		t.Fatalf("expected QR=1 rejected, got %q", got)
	}
	badQD := append([]byte(nil), q...)
	badQD[5] = 2
	if got := ParseDNSQuestionName(badQD); got != "" {
		t.Fatalf("expected QDCOUNT=2 rejected, got %q", got)
	}
	ptrPkt := []byte{
		0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0xC0, 0x0C, 0x00, 0x01, 0x00, 0x01,
	}
	if got := ParseDNSQuestionName(ptrPkt); got != "" {
		t.Fatalf("expected compression pointer rejected, got %q", got)
	}
	nx := BuildNXDomain(q)
	if len(nx) != len(q) || nx[3]&0x0F != 3 {
		t.Fatalf("expected NXDOMAIN rcode=3, got %x", nx[3])
	}
	if binary.BigEndian.Uint16(nx[6:8]) != 0 || binary.BigEndian.Uint16(nx[8:10]) != 0 || binary.BigEndian.Uint16(nx[10:12]) != 0 {
		t.Fatalf("expected NXDOMAIN AN/NS/AR counts zeroed, got %x", nx[6:12])
	}

	// DNSSinkhole.Run exits cleanly when context is cancelled.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- sh.Run(ctx, "127.0.0.1:0", slog.Default())
	}()
	time.Sleep(25 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("DNSSinkhole.Run returned error on cancel: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("DNSSinkhole.Run did not exit cleanly after cancel")
	}

	bat := filepath.Join(dir, "cap")
	thm := filepath.Join(dir, "temp")
	_ = os.WriteFile(bat, []byte("79\n"), 0o600)
	_ = os.WriteFile(thm, []byte("36500\n"), 0o600)
	st := ReadSysfsStats(bat, thm, "")
	if st.BatteryPct != 79 || st.TempC != 36.5 {
		t.Fatalf("unexpected sysfs stats: %+v", st)
	}
}

func TestSatellitePrivilegeAndDoctor(t *testing.T) {
	t.Parallel()
	isRoot := runtime.GOOS != "windows" && os.Geteuid() == 0
	if isRoot {
		if err := verifyExecutionPrivileges(false); err == nil {
			t.Fatal("expected verifyExecutionPrivileges(false) to fail as root")
		}
	} else {
		if err := verifyExecutionPrivileges(false); err != nil {
			t.Fatalf("verifyExecutionPrivileges(false) failed for non-root: %v", err)
		}
	}
	if err := verifyExecutionPrivileges(true); err != nil {
		t.Fatalf("verifyExecutionPrivileges(true) failed: %v", err)
	}

	dir := t.TempDir()
	checks := runDoctor(dir, "https://127.0.0.1:9443", false, false)
	if len(checks) < 4 {
		t.Fatalf("expected >= 4 doctor checks with --host, got %d (%+v)", len(checks), checks)
	}
	for _, c := range checks {
		if !c.OK {
			t.Fatalf("doctor check %q failed: %s", c.Name, c.Detail)
		}
	}

	// Plaintext http:// without --allow-legacy-http must fail Host URL Policy in doctor.
	httpFail := runDoctor(dir, "http://127.0.0.1:9443", false, false)
	foundFail := false
	for _, c := range httpFail {
		if c.Name == "Host URL Policy" && !c.OK {
			foundFail = true
		}
	}
	if !foundFail {
		t.Fatalf("expected doctor Host URL Policy failure for http:// without allowLegacyHTTP: %+v", httpFail)
	}

	httpPass := runDoctor(dir, "http://127.0.0.1:9443", true, false)
	for _, c := range httpPass {
		if !c.OK {
			t.Fatalf("expected doctor check %q to pass with allowLegacyHTTP=true: %s", c.Name, c.Detail)
		}
	}
}
