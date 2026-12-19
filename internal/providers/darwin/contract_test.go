package darwin

import (
	"runtime"
	"testing"

	"cyberdeck/internal/providers"
)

func TestContractDarwinRegistryInterfaces(t *testing.T) {
	reg := NewRegistry()
	if reg == nil {
		t.Fatal("NewRegistry() returned nil")
	}
	var _ providers.TelemetryProvider = reg.Telemetry
	var _ providers.AudioProvider = reg.Audio
	var _ providers.MediaProvider = reg.Media
	var _ providers.InputProvider = reg.Input
	var _ providers.WindowMgrProvider = reg.WindowMgr
	var _ providers.OpsProvider = reg.Ops

	if reg.Telemetry == nil || reg.Audio == nil || reg.Media == nil || reg.Input == nil || reg.WindowMgr == nil || reg.Ops == nil {
		t.Fatalf("NewRegistry() left required provider nil: %+v", reg)
	}

	if runtime.GOOS != "darwin" {
		if ok, reason := reg.Telemetry.Available(); ok || reason != "unsupported_os" {
			t.Fatalf("non-darwin Telemetry.Available() = (%v, %q), want (false, unsupported_os)", ok, reason)
		}
	}
}

func TestContractDarwinParsers(t *testing.T) {
	vmSample := `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                               10000.
Pages active:                             20000.
Pages inactive:                            5000.
Pages speculative:                         1000.
Pages wired down:                         10000.
Pages occupied by compressor:              5000.
`
	used, err := ParseVMStat(vmSample)
	if err != nil {
		t.Fatalf("ParseVMStat: %v", err)
	}
	wantUsed := uint64(35000) * 16384
	if used != wantUsed {
		t.Fatalf("ParseVMStat = %d, want %d", used, wantUsed)
	}

	dfSample := `Filesystem     1024-blocks      Used Available Capacity iused ifree %iused  Mounted on
/dev/disk3s1s1   482797652 241398826 241398826    50%  400000 1000000    0%   /
`
	diskPct, err := ParseDF(dfSample)
	if err != nil {
		t.Fatalf("ParseDF: %v", err)
	}
	if diskPct < 49.9 || diskPct > 50.1 {
		t.Fatalf("ParseDF = %v, want 50.0", diskPct)
	}

	netSample := `Name  Mtu   Network       Address            Ipkts Ierrs     Ibytes    Opkts Oerrs     Obytes  Coll
lo0   16384 <Link#1>                        10000     0    9999999    10000     0    9999999     0
en0   1500  <Link#4>      aa:bb:cc:dd:ee:ff   100     0       1500      200     0       2500     0
en1   1500  <Link#5>      aa:bb:cc:dd:ee:00    50     0        500       50     0       1500     0
`
	rx, tx, err := ParseNetstat(netSample)
	if err != nil {
		t.Fatalf("ParseNetstat: %v", err)
	}
	if rx != 2000 || tx != 4000 {
		t.Fatalf("ParseNetstat = (rx=%d, tx=%d), want (2000, 4000) excluding lo0", rx, tx)
	}
}
