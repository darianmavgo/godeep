package godev

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestProgressCommitLeavesOutEventsInGit: rows someone committed with plain
// git commit, still marked pending, don't show up in the next commit message,
// also when they come in through a merge.
func TestProgressCommitLeavesOutEventsInGit(t *testing.T) {
	root := t.TempDir()
	// The user's own git settings and hooks stay out of it.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "test")
	git("config", "user.email", "test@example.com")
	r := &Run{ctx: t.Context(), root: root}
	set := func(capability string) {
		t.Helper()
		if err := progressDBCmd(r, []string{"set", "apps/sh", capability, "--agent", "claude", "--notes", "It works."}); err != nil {
			t.Fatal(err)
		}
	}
	commit := func() error { return progressDBCmd(r, []string{"commit"}) }
	subject := func() string { return git("log", "-1", "--format=%s") }

	set("first") // no commit yet
	if err := commit(); err != nil {
		t.Fatal(err)
	}
	if got := subject(); got != "sh: first: It works" {
		t.Fatalf("subject %q", got)
	}
	if err := commit(); err == nil || !strings.Contains(err.Error(), "nothing pending") {
		t.Fatalf("a second commit: %v", err)
	}
	if err := progressDBCmd(r, []string{"md", "--check"}); err != nil {
		t.Error(err)
	}

	// Another thread commits its row with plain git, and it is merged here.
	git("checkout", "-q", "-b", "other")
	set("theirs")
	git("commit", "-qam", "their own title")
	git("checkout", "-q", "main")
	git("commit", "-q", "--allow-empty", "-m", "meanwhile")
	git("merge", "-q", "--no-edit", "other")
	if err := commit(); err == nil {
		t.Fatalf("nothing new, yet it committed %q", subject())
	}

	set("mine")
	if err := commit(); err != nil {
		t.Fatal(err)
	}
	if got := git("log", "-1", "--format=%B"); !strings.HasPrefix(got, "sh: mine: It works\n") || strings.Contains(got, "theirs") {
		t.Errorf("message:\n%s", got)
	}
	out, err := exec.Command("sqlite3", filepath.Join(root, "docs", "progress.db"), "SELECT count(*) FROM pending").Output()
	if err == nil && strings.TrimSpace(string(out)) != "0" {
		t.Errorf("%s rows still marked pending", out)
	}
	if _, err := os.Stat(filepath.Join(root, "docs", "Progress.md")); err != nil {
		t.Error(err)
	}
}
