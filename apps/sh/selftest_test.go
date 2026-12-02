package sh

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/kernel/dev"
	"godeep/kernel/klog"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
)

func TestSelftestOnHost(t *testing.T) {
	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	ns.Mount("ram", memfs.New("ram"))
	ns.Mount("GODEEPDATA", memfs.New("GODEEPDATA"))
	var out bytes.Buffer
	env := Env{Table: proc.NewTable(), FS: ns, Out: &out}
	if err := selftestCmd(ctx, env, nil, nil); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{
		"--- PASS: TestCores",
		"--- PASS: TestHeap",
		"--- PASS: TestSpawn",
		"--- PASS: TestKill",
		"--- PASS: TestPing",
		"--- PASS: TestRAM",
		"--- SKIP: TestDevices",
		"--- SKIP: TestNet",
		"--- SKIP: TestDisplay",
		"--- SKIP: TestSMP",
		"--- SKIP: TestRTKit",
		"--- PASS: TestSQLite",
		"--- PASS: TestSQLFS",
		"ok\tgodeep",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q\n%s", want, got)
		}
	}
}

func TestSelftestGoesToTheKernelLog(t *testing.T) {
	var console, out bytes.Buffer
	log := klog.New(&console, 0)
	if err := selftestCmd(context.Background(), Env{Out: &out, Log: log}, nil, []string{"Cores"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log.Bytes()), "--- PASS: TestCores") {
		t.Fatalf("kernel log: %q", log.Bytes())
	}
	if console.Len() != 0 {
		t.Fatalf("echoed to the console again: %q", console.String())
	}
}

func TestSelftestFilter(t *testing.T) {
	var out bytes.Buffer
	env := Env{Out: &out}
	if err := selftestCmd(context.Background(), env, nil, []string{"Cores"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "--- PASS: TestCores") || strings.Contains(out.String(), "TestHeap") {
		t.Fatalf("filter:\n%s", out.String())
	}
}

var registerRTKitFakes sync.Once

func TestSelftestRTKit(t *testing.T) {
	registerRTKitFakes.Do(func() {
		dev.Register(dev.Driver{Compatible: "apple,t6000-smc", Run: func(ctx context.Context, d *dev.Device) error {
			return errors.New("smc: firmware: no HELLO (mailbox sent 1, received 0; last: +0s > ep 0x00 0x0060000000000220)")
		}})
		dev.Register(dev.Driver{Compatible: "apple,t6000-nvme-ans2", Run: func(ctx context.Context, d *dev.Device) error {
			d.Ready(struct{}{})
			<-ctx.Done()
			return nil
		}})
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := dev.NewManager(proc.NewTable(), nil, nil)
	m.Start(ctx, []dev.Node{{Name: "smc", Compatible: "apple,t6000-smc"}, {Name: "nvme0", Compatible: "apple,t6000-nvme-ans2"}})
	if _, err := m.Get(ctx, "nvme0"); err != nil {
		t.Fatal(err)
	}
	var err error
	for range 200 { // until the smc driver has failed (then it waits to restart)
		if err = testRTKit(ctx, Env{Dev: m}); err != nil && strings.Contains(err.Error(), "firmware") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err == nil || !strings.Contains(err.Error(), "smc:") || !strings.Contains(err.Error(), "last: +0s > ep 0x00") || strings.Contains(err.Error(), "nvme0") {
		t.Fatalf("testRTKit: %v", err)
	}
}
