package sh

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"godeep/fs/memfs"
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
		"--- PASS: TestSQLite",
		"ok\tgodeep",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q\n%s", want, got)
		}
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
