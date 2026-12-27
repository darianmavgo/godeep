package sh

import (
	"bytes"
	"context"

	"strings"

	"testing"

	"godeep/fs/memfs"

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
	if i := strings.Index(got, "--- PASS: TestSMPStress"); i >= 0 {
		t.Log(got[i:min(len(got), i+800)]) // the host's numbers, for comparison with the Mac's
	}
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
		"--- SKIP: TestSMP (",
		"--- PASS: TestSMPStress",
		"GC with ",
		"--- SKIP: TestRTKit",
		"--- PASS: TestSQLite",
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

func TestSelftestListAndTargets(t *testing.T) {
	var out bytes.Buffer
	if err := selftestCmd(context.Background(), Env{Out: &out}, nil, []string{"-list"}); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "TestRTKit") || !strings.Contains(s, "TestANE") || !strings.Contains(s, "TestTailscale") || !strings.Contains(s, "mac") || !strings.Contains(s, "(this is host)") {
		t.Fatalf("-list:\n%s", s)
	}
	out.Reset()
	if err := selftestCmd(context.Background(), Env{Out: &out}, nil, []string{"RTKit", "TestANE", "TestTailscale"}); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "--- SKIP: TestRTKit") || !strings.Contains(s, "--- SKIP: TestANE") || !strings.Contains(s, "--- SKIP: TestTailscale") || !strings.Contains(s, "for mac only (this is host)") {
		t.Fatalf("Mac-only test on the host:\n%s", s)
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
