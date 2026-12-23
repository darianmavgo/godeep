package sh

import (
	"bytes"
	"strings"
	"testing"

	"godeep/fs/hostdir"
	"godeep/kernel/vfs"
)

// A dev cycle's end in godeep's shell: a row, and the commit it makes, in a
// checkout on a volume.
func TestGodevProgress(t *testing.T) {
	mod := "module godeep\n"
	dir := forkedRepo(t, map[string]string{"go.mod": mod, "a": "a\n"}, map[string]string{"a": "b\n"}, map[string]string{"c": "c\n"})
	vol, err := hostdir.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	ns := vfs.New(t.Context(), nil)
	ns.Mount("work", vol)
	run := func(args ...string) (string, error) {
		var buf bytes.Buffer
		env := Env{Out: &buf, FS: ns, Cwd: "/work"}
		cmd := godevCmd
		if args[0] == "git" {
			cmd, args = gitCmd, args[1:]
		}
		err := cmd(t.Context(), env, nil, args)
		return buf.String(), err
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := run(args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return out
	}
	must("progress", "set", "apps/sh", "godev", "--agent", "claude", "--started", "2026-12-23", "--notes", "It commits.")
	putFile(t, dir, "a", "staged\n")
	must("git", "add", "a")
	if out := must("progress", "message"); !strings.HasPrefix(out, "sh: godev: It commits\n") {
		t.Errorf("message:\n%s", out)
	}
	must("progress", "commit", "--trailer", "X-By: y")
	got := hostGit(t, dir, "log", "-1", "--format=%B")
	if !strings.HasPrefix(got, "sh: godev: It commits\n") || !strings.Contains(got, "X-By: y") {
		t.Errorf("commit:\n%s", got)
	}
	if got := hostGit(t, dir, "show", "--name-only", "--format=", "HEAD"); strings.Join(strings.Fields(got), " ") != "a docs/Progress.md docs/progress.db" {
		t.Errorf("files: %s", got)
	}
	if out := must("progress", "ls"); !strings.Contains(out, "started 2026-12-23") {
		t.Errorf("ls: %s", out)
	}
	must("progress", "md", "--check")
	if _, err := run("progress", "commit"); err == nil || !strings.Contains(err.Error(), "nothing pending") {
		t.Errorf("a second commit: %v", err)
	}
	if s := must("git", "status", "-s"); s != "" {
		t.Errorf("status: %s", s)
	}
}
