//go:build !godeep && !aix && !plan9 && !wasip1

package sh

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestGitHelloFile uses the shell's git builtin on this godeep checkout.
// It writes docs/hellogit.txt into the real worktree and checks that
// git status and git log read that same repository. There is no other repo.
// The file is removed again when the test ends.
func TestGitHelloFile(t *testing.T) {
	root := godeepRepo(t)
	head := repoHEAD(t, root)
	if len(head) < 7 {
		t.Fatalf("HEAD hash %q is too short", head)
	}

	stamp := time.Now().Format(time.RFC3339)
	line := "hello " + stamp + "\n"
	path := filepath.Join(root, "docs", "hellogit.txt")
	// Leave the worktree as it was: remove the file, or restore what it held.
	orig, origErr := os.ReadFile(path)
	t.Cleanup(func() {
		if origErr == nil {
			os.WriteFile(path, orig, 0o644)
		} else {
			os.Remove(path)
		}
	})
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(line); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(got), line) {
		t.Fatalf("docs/hellogit.txt = %q, want it to end with %q", got, line)
	}
	when := strings.TrimPrefix(strings.TrimSuffix(line, "\n"), "hello ")
	if _, err := time.Parse(time.RFC3339, when); err != nil {
		t.Fatalf("timestamp %q: %v", when, err)
	}

	t.Chdir(root)

	status := gitOut(t, "status")
	if !strings.Contains(status, "hellogit.txt") {
		t.Fatalf("git status did not list docs/hellogit.txt:\n%s", clip(status))
	}

	log := gitOut(t, "log")
	first, _, _ := strings.Cut(log, "\n")
	hash, _, ok := strings.Cut(first, " ")
	if !ok || hash != head[:7] {
		t.Fatalf("git log HEAD = %q, want %s", first, head[:7])
	}
}

func gitOut(t *testing.T, sub string) string {
	t.Helper()
	var buf bytes.Buffer
	err := gitCmd(context.Background(), Env{Out: &buf}, nil, []string{sub})
	if err != nil {
		t.Fatalf("git %s: %v\n%s", sub, err, clip(buf.String()))
	}
	if buf.Len() == 0 {
		t.Fatalf("git %s: empty output", sub)
	}
	return buf.String()
}

// godeepRepo walks up to the checkout that contains this test. It fails
// when that checkout is missing, so the test cannot run against a stand-in.
func godeepRepo(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		gitPath := filepath.Join(dir, ".git")
		modPath := filepath.Join(dir, "go.mod")
		if st, err := os.Stat(gitPath); err == nil && st.IsDir() {
			mod, err := os.ReadFile(modPath)
			first, _, _ := strings.Cut(string(mod), "\n")
			if err == nil && strings.TrimSpace(first) == "module godeep" { // CRLF on a Windows checkout
				if _, err := os.Stat(filepath.Join(gitPath, "HEAD")); err != nil {
					t.Fatalf("%s has no HEAD: %v", gitPath, err)
				}
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("godeep git repository not found above the test")
		}
		dir = parent
	}
}

// repoHEAD reads the hash .git actually stores for HEAD.
func repoHEAD(t *testing.T, root string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, ".git", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(b))
	if !strings.HasPrefix(line, "ref: ") {
		return line
	}
	ref := strings.TrimPrefix(line, "ref: ")
	loose := filepath.Join(root, ".git", filepath.FromSlash(ref))
	if rb, err := os.ReadFile(loose); err == nil {
		return strings.TrimSpace(string(rb))
	}
	packed, err := os.ReadFile(filepath.Join(root, ".git", "packed-refs"))
	if err != nil {
		t.Fatalf("HEAD ref %s is not a loose ref and packed-refs is unreadable: %v", ref, err)
	}
	for _, row := range strings.Split(string(packed), "\n") {
		row = strings.TrimSpace(row)
		if row == "" || strings.HasPrefix(row, "#") || strings.HasPrefix(row, "^") {
			continue
		}
		hash, name, ok := strings.Cut(row, " ")
		if ok && name == ref {
			return hash
		}
	}
	t.Fatalf("HEAD ref %s not in packed-refs", ref)
	return ""
}

func clip(s string) string {
	const n = 2000
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n…"
}
