package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDNSSinkholeAndSysfs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bl := filepath.Join(dir, "block.txt")
	_ = os.WriteFile(bl, []byte("# comment\n0.0.0.0 ads.example.com\ntracker.test\n"), 0o600)

	sh, err := NewDNSSinkhole(bl, "1.1.1.1:53")
	if err != nil {
		t.Fatalf("NewDNSSinkhole: %v", err)
	}
	if !sh.IsBlocked("ads.example.com") || !sh.IsBlocked("sub.tracker.test.") {
		t.Fatal("expected blocked domains to match")
	}
	if sh.IsBlocked("cyberdeck.local") {
		t.Fatal("unexpected block of allowed domain")
	}

	// Build query packet for "ads.example.com".
	q := []byte{
		0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		3, 'a', 'd', 's', 7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 3, 'c', 'o', 'm', 0,
		0x00, 0x01, 0x00, 0x01,
	}
	if got := ParseDNSQuestionName(q); got != "ads.example.com" {
		t.Fatalf("ParseDNSQuestionName = %q", got)
	}
	nx := BuildNXDomain(q)
	if len(nx) != len(q) || nx[3]&0x0F != 3 {
		t.Fatalf("expected NXDOMAIN rcode=3, got %x", nx[3])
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
