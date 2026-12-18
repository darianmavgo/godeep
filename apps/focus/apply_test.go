package focus

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// A database that is not blocking, and has never applied a block, must
// not touch the computer. The hosts file may hold a block from the
// person's real session, recorded in a different database.
func TestApplyIfNeededSkipsADatabaseThatNeverApplied(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	msg, err := ApplyIfNeeded(context.Background(), st)
	if err != nil || msg != "" {
		t.Fatalf("ApplyIfNeeded() = %q, %v", msg, err)
	}
}

func TestReconcileSkipsHostsFileWhenDatabaseNeverApplied(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	hosts := filepath.Join(dir, "hosts")
	want := RewriteHosts("127.0.0.1 localhost\n", []string{"x.com"})
	if err := os.WriteFile(hosts, []byte(want), 0o644); err != nil {
		t.Fatal(err)
	}
	st := settings.Open(memfs.New("GODEEPDATA"))
	if err := st.Put(ctx, settings.FocusConfig, "hosts_file", hosts); err != nil {
		t.Fatal(err)
	}
	msg, active := reconcile(ctx, st)
	if msg != "" || active {
		t.Fatalf("reconcile() = %q, %v; want empty, false", msg, active)
	}
	got, err := os.ReadFile(hosts)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("reconcile modified hosts file:\ngot:\n%s\nwant:\n%s", got, want)
	}
}
