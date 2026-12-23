package godev

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitShortCommitReadsCheckoutAndWorktree(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	want, err := exec.Command("git", "-C", root, "rev-parse", "--short=8", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	sha := strings.TrimSpace(string(want))
	if got := gitShortCommit(root); got != sha {
		t.Fatalf("checkout: got %q want %q", got, sha)
	}

	dir := t.TempDir()
	gitDir := gitDirOf(root)
	if gitDir == "" {
		t.Fatal("no git directory")
	}
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := gitShortCommit(dir); got != sha {
		t.Fatalf("worktree file: got %q want %q", got, sha)
	}

	ship := filepath.Join(filepath.Dir(root), "godeep-ship")
	if _, err := os.Stat(filepath.Join(ship, ".git")); err == nil {
		shipWant, err := exec.Command("git", "-C", ship, "rev-parse", "--short=8", "HEAD").Output()
		if err != nil {
			t.Fatal(err)
		}
		if got := gitShortCommit(ship); got != strings.TrimSpace(string(shipWant)) {
			t.Fatalf("worktree: got %q want %q", got, strings.TrimSpace(string(shipWant)))
		}
	}
}
