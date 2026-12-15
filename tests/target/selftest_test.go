package target

import "testing"

// Real output: `selftest` over ssh to godeep on Parallels (2026-12-02).
const sshReport = `=== RUN   TestCores
--- PASS: TestCores (0s)
=== RUN   TestHeap
--- PASS: TestHeap (0s)
=== RUN   TestRTKit
--- SKIP: TestRTKit (0s)
    no RTKit coprocessors
=== RUN   TestSQLite
    GODEEPDATA:selftest.db (memfs): 2000 rows written in 3ms, read back in 1ms, sha256 2f9164e716ff, integrity ok
--- PASS: TestSQLite (4ms)
PASS
ok	godeep	16ms
`

// Real output: the result lines of the same report in the kernel log
// (dmesg) of a godeep.native boot on Parallels (2026-12-02), as grep showed
// them (selftest also records into klog).
const dmesgReport = `[     5.024] --- PASS: TestCores (0s)
[     5.027] --- PASS: TestHeap (0s)
[     5.051] --- SKIP: TestRTKit (0s)
[     5.051]     no RTKit coprocessors
[     5.061] --- PASS: TestSQLite (9ms)
[     5.061] ok	godeep	39ms
`

func TestParseSelftestSSH(t *testing.T) {
	r, ok := ParseSelftest(sshReport)
	if !ok || len(r) != 4 {
		t.Fatalf("%v %+v", ok, r)
	}
	if r[2] != (Result{"TestRTKit", "SKIP", "no RTKit coprocessors"}) || r[3].Status != "PASS" || r[3].Name != "TestSQLite" {
		t.Fatalf("%+v", r)
	}
}

func TestParseSelftestKernelLog(t *testing.T) {
	r, ok := ParseSelftest(dmesgReport)
	if !ok || len(r) != 4 || r[2].Reason != "no RTKit coprocessors" {
		t.Fatalf("%v %+v", ok, r)
	}
	if _, ok := ParseSelftest("[ 1.0] sshd: listening\n"); ok {
		t.Fatal("found a report in a log without one")
	}
}

func TestParseSelftestTakesTheLast(t *testing.T) {
	two := sshReport + "godeep$ selftest Cores\n=== RUN   TestCores\n--- FAIL: TestCores (0s)\n    GOMAXPROCS=1\nFAIL\n"
	r, ok := ParseSelftest(two)
	if !ok || len(r) != 1 || r[0].Status != "FAIL" || r[0].Reason != "GOMAXPROCS=1" {
		t.Fatalf("%v %+v", ok, r)
	}
}

// Real output: godeep/log.txt of the first unattended native boot
// (2026-12-15), where ntpd logged in the middle of the report.
const interleavedReport = `[     8.437] machw: updated 174 built-in hardware status rows in godeep.db
[     9.924] === RUN   TestSMP
[     9.927] --- PASS: TestSMP (0s)
[     9.930] === RUN   TestSMPStress
[    10.012] ntpd: pool.ntp.org: context deadline exceeded (retrying every minute)
[    10.869] --- PASS: TestSMPStress (926ms)
[    10.869]     ping-pong: 20000 round trips on 10 pairs in 4ms (210ns each)
[    10.871] === RUN   TestRTKit
[    10.873] --- PASS: TestRTKit (0s)
[    10.884] PASS
[    10.884] ok	godeep	952ms
`

func TestParseSelftestInterleaved(t *testing.T) {
	r, ok := ParseSelftest(interleavedReport)
	if !ok || len(r) != 3 || r[0].Name != "TestSMP" || r[2].Name != "TestRTKit" {
		t.Fatalf("%v %+v", ok, r)
	}
}
