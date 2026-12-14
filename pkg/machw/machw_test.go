package machw

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"godeep/kernel/dev"
)

func TestSchemaSeedSyncAndRender(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite3.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	seed := append(siliconSecurityRows(),
		classifyFDTNode("/soc/sep@396400000", "apple,sep", "apple,sep", "0x396400000", "okay"),
		classifyFDTNode("/soc/spi@39b108000/fingerprint@0", "apple,mesa-fingerprint", "apple,mesa-fingerprint", "0x0", "okay"),
		classifyFDTNode("/soc/crypto@39b060000", "apple,t6000-aes", "apple,t6000-aes, apple,aes", "0x39b060000", "okay"),
		classifyFDTNode("/soc/nvme@393cc0000", "apple,t6000-nvme-ans2", "apple,t6000-nvme-ans2", "0x393cc0000", "okay"),
		classifyFDTNode("/soc/sart@393c50000", "apple,t6000-sart", "apple,t6000-sart", "0x393c50000", "okay"),
		classifyFDTNode("/soc/mbox@38f408000", "apple,t6000-asc-mailbox", "apple,t6000-asc-mailbox", "0x38f408000", "okay"),
		classifyFDTNode("/soc/isp@384000000", "apple,t6000-isp", "apple,t6000-isp", "0x384000000", "okay"),
	)
	if err := SeedFromRows(ctx, db, seed); err != nil {
		t.Fatalf("SeedFromRows: %v", err)
	}

	// Non-Mac SyncLive must be a no-op.
	n, err := SyncLive(ctx, db, BootInfo{
		BootID:   "hosted-1",
		AppleM1:  false,
		NumCores: 8,
	})
	if err != nil || n != 0 {
		t.Fatalf("non-Mac SyncLive: got (%d, %v), want (0, nil)", n, err)
	}

	// Native Apple M1 SyncLive updates nvme0 + coupled sart/mbox and marks isp0 failed,
	// while keeping closed security hardware (SEP, Touch ID) wont_build.
	n, err = SyncLive(ctx, db, BootInfo{
		BootID:    "boot-1",
		Timestamp: "2026-12-14 10:00",
		Rev:       "test-rev",
		AppleM1:   true,
		Statuses: []dev.Status{
			{Name: "nvme0", Compatible: "apple,t6000-nvme-ans2", State: dev.Ready, Reg: []dev.Range{{Base: 0x393cc0000}}},
			{Name: "isp0", Compatible: "apple,t6000-isp", State: dev.Failed, Reg: []dev.Range{{Base: 0x384000000}}},
			{Name: "sep@396400000", Compatible: "apple,sep", State: dev.NoDriver, Reg: []dev.Range{{Base: 0x396400000}}},
		},
	})
	if err != nil {
		t.Fatalf("SyncLive: %v", err)
	}
	if n < 3 {
		t.Fatalf("expected >= 3 updated rows, got %d", n)
	}

	rows, err := QueryRows(ctx, db, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Row{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	if got := byID["/soc/nvme@393cc0000"]; got.BootStatus != StatusConfirmed || got.BootCount != 1 {
		t.Fatalf("nvme0: got status=%q count=%d", got.BootStatus, got.BootCount)
	}
	if got := byID["/soc/sart@393c50000"]; got.BootStatus != StatusConfirmed {
		t.Fatalf("sart coupled to nvme0: got %q, want confirmed", got.BootStatus)
	}
	if got := byID["/soc/isp@384000000"]; got.BootStatus != StatusFailed {
		t.Fatalf("isp0: got %q, want failed", got.BootStatus)
	}
	if got := byID["/soc/sep@396400000"]; got.BootStatus != StatusWontBuild || !got.IsSecurity {
		t.Fatalf("sep: got status=%q sec=%v, want wont_build/true", got.BootStatus, got.IsSecurity)
	}
	if got := byID["/soc/spi@39b108000/fingerprint@0"]; got.BootStatus != StatusWontBuild || !got.IsSecurity {
		t.Fatalf("mesa: got status=%q sec=%v, want wont_build/true", got.BootStatus, got.IsSecurity)
	}

	// Second call within the SAME BootID must not double-increment boot_count.
	if _, err := SyncLive(ctx, db, BootInfo{
		BootID:    "boot-1",
		Timestamp: "2026-12-14 10:01",
		Rev:       "test-rev",
		AppleM1:   true,
		Statuses: []dev.Status{
			{Name: "nvme0", Compatible: "apple,t6000-nvme-ans2", State: dev.Ready, Reg: []dev.Range{{Base: 0x393cc0000}}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	rows2, err := QueryRows(ctx, db, Filter{Search: "nvme-ans2"})
	if err != nil || len(rows2) != 1 || rows2[0].BootCount != 1 {
		t.Fatalf("same-boot re-sync incremented boot_count: %+v (%v)", rows2, err)
	}

	sum, err := QuerySummary(ctx, db)
	if err != nil || len(sum) == 0 {
		t.Fatalf("QuerySummary: %v %+v", err, sum)
	}
	md := RenderMarkdown(rows, sum)
	for _, want := range []string{"Secure Enclave Processor (SEP)", "Touch ID Fingerprint Sensor (Mesa)", "Hardware AES Crypto Engine", "SecureROM"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q", want)
		}
	}
}

func TestBuildFromRealBoardDTB(t *testing.T) {
	dtb, err := os.ReadFile("../../bin/omarchy/native/board.dtb")
	if err != nil {
		t.Skip("bin/omarchy/native/board.dtb not present")
	}
	rows, err := BuildFromFDT(dtb)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 200 {
		t.Fatalf("expected >= 200 built-in hardware rows, got %d", len(rows))
	}
	ApplyEvidence(rows, KnownNativeEvidence())
	var secCount, confCount int
	var hasSEP, hasMesa, hasAES, hasSecureROM bool
	for _, r := range rows {
		if r.IsSecurity {
			secCount++
		}
		if r.BootStatus == StatusConfirmed {
			confCount++
		}
		switch r.ID {
		case "/soc/sep@396400000":
			hasSEP = true
		case "/soc/spi@39b108000/fingerprint@0":
			hasMesa = true
		case "/soc/crypto@39b060000":
			hasAES = true
		case "/adt/securerom":
			hasSecureROM = true
		}
	}
	if !hasSEP || !hasMesa || !hasAES || !hasSecureROM {
		t.Fatalf("missing security hardware: sep=%v mesa=%v aes=%v securerom=%v", hasSEP, hasMesa, hasAES, hasSecureROM)
	}
	if secCount < 10 || confCount < 40 {
		t.Fatalf("unexpected counts: sec=%d conf=%d total=%d", secCount, confCount, len(rows))
	}
	seenTest := map[string]bool{}
	for _, r := range rows {
		if r.GoTest == "" {
			t.Errorf("%s: missing GoTest", r.ID)
		}
		if seenTest[r.GoTest] {
			t.Errorf("%s: duplicate GoTest %q", r.ID, r.GoTest)
		}
		seenTest[r.GoTest] = true
		if r.TestStatus == "" {
			t.Errorf("%s: missing TestStatus", r.ID)
		}
		if r.DemoCmd == "" || r.DemoDesc == "" || r.DemoStatus == "" {
			t.Errorf("%s: incomplete demo metadata: cmd=%q desc=%q status=%q", r.ID, r.DemoCmd, r.DemoDesc, r.DemoStatus)
		}
	}
}
