//go:build !godeep && !aix && !plan9 && !wasip1

package sh

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"

	"godeep/fs/hostdir"
	"godeep/internal/merge3"
	"godeep/kernel/vfs"
)

// hostGit runs the installed git, which makes and checks the repositories.
func hostGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, b)
	}
	return strings.TrimSpace(string(b))
}

func shGit(args ...string) (string, error) {
	var buf bytes.Buffer
	err := gitCmd(context.Background(), Env{Out: &buf}, nil, args)
	return buf.String(), err
}

func putFile(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// forkedRepo has a branch main, checked out, and a branch side, each with a
// commit of its own: side's files are in theirs, main's in ours ("": deleted).
func forkedRepo(t *testing.T, base, ours, theirs map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git here")
	}
	dir := t.TempDir()
	commit := func(files map[string]string, msg string) {
		for n, s := range files {
			if s == "" {
				hostGit(t, dir, "rm", "-q", n)
			} else {
				putFile(t, dir, n, s)
			}
		}
		hostGit(t, dir, "add", "-A")
		hostGit(t, dir, "commit", "-q", "-m", msg)
	}
	hostGit(t, dir, "init", "-q", "-b", "main")
	hostGit(t, dir, "config", "core.autocrlf", "false")
	commit(base, "base")
	hostGit(t, dir, "checkout", "-q", "-b", "side")
	commit(theirs, "side")
	hostGit(t, dir, "checkout", "-q", "main")
	commit(ours, "main")
	t.Chdir(dir)
	return dir
}

func TestGitMergeThreeWay(t *testing.T) {
	dir := forkedRepo(t,
		map[string]string{"a.txt": "1\n2\n3\n4\n5\n", "gone": "x\n", "d/keep": "k\n", "d/e/old": "o\n"},
		map[string]string{"a.txt": "one\n2\n3\n4\n5\n", "ours": "o\n", "d/keep": "kept\n"},
		map[string]string{"a.txt": "1\n2\n3\n4\nfive\n", "gone": "", "d/e/old": "", "d/new": "n\n"})
	want := hostGit(t, dir, "merge-tree", "--write-tree", "main", "side")

	putFile(t, dir, "d/keep", "edited\n")
	if out, err := shGit("merge", "side"); err == nil {
		t.Fatalf("merged over a change that isn't committed: %s", out)
	}
	hostGit(t, dir, "checkout", "-q", "d/keep")
	putFile(t, dir, "d/new", "mine\n")
	if out, err := shGit("merge", "side"); err == nil || !strings.Contains(err.Error(), "d/new") {
		t.Fatalf("merged over an unknown file: %v %s", err, out)
	}
	if err := os.Remove(filepath.Join(dir, "d", "new")); err != nil {
		t.Fatal(err)
	}
	putFile(t, dir, "ours", "staged\n")
	hostGit(t, dir, "add", "ours")
	if out, err := shGit("merge", "side"); err == nil {
		t.Fatalf("merged over a staged change: %s", out)
	}
	hostGit(t, dir, "reset", "-q", "--hard")

	if out, err := shGit("merge", "side"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := hostGit(t, dir, "rev-parse", "HEAD^{tree}"); got != want {
		t.Errorf("tree %s, git makes %s", got, want)
	}
	if got := hostGit(t, dir, "log", "-1", "--format=%s|%P"); got != "Merge branch 'side'|"+hostGit(t, dir, "rev-parse", "HEAD^1")+" "+hostGit(t, dir, "rev-parse", "side") {
		t.Errorf("commit: %s", got)
	}
	if s := hostGit(t, dir, "status", "--porcelain"); s != "" {
		t.Errorf("status after the merge:\n%s", s)
	}
	hostGit(t, dir, "fsck", "--strict")
	if out, err := shGit("merge", "side"); err != nil || !strings.Contains(out, "up to date") {
		t.Errorf("again: %v %s", err, out)
	}
}

func TestGitMergeConflict(t *testing.T) {
	dir := forkedRepo(t,
		map[string]string{"a": "1\n2\n3\n", "b": "b\n", "c": "c\n", "z": "z\n"},
		map[string]string{"a": "1\nours\n3\n", "b": "", "c": "c2\n"},
		map[string]string{"a": "1\ntheirs\n3\n", "b": "changed\n", "z": "z2\n"})
	head := hostGit(t, dir, "rev-parse", "HEAD")
	merge := func() {
		t.Helper()
		if out, err := shGit("merge", "side"); err == nil || !strings.Contains(err.Error(), "2 conflicts") {
			t.Fatalf("merge: %v\n%s", err, out)
		}
	}
	merge()
	if got := hostGit(t, dir, "rev-parse", "HEAD"); got != head {
		t.Fatalf("HEAD moved to %s", got)
	}
	if b, _ := os.ReadFile("a"); string(b) != "1\n<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> side\n3\n" {
		t.Fatalf("a: %q", b)
	}
	// The installed git sees the same merge under way.
	if s := hostGit(t, dir, "status", "--porcelain"); s != "UU a\nDU b\nM  z" {
		t.Fatalf("git status:\n%s", s)
	}
	if out, err := shGit("status"); err != nil || !strings.Contains(out, "Conflicts to resolve:\n  a\n  b\n") {
		t.Fatalf("status: %v\n%s", err, out)
	}
	if out, err := shGit("merge", "--abort"); err != nil {
		t.Fatalf("abort: %v\n%s", err, out)
	}
	if s := hostGit(t, dir, "status", "--porcelain"); s != "" {
		t.Fatalf("after abort:\n%s", s)
	}

	merge()
	if out, err := shGit("commit", "-m", "early"); err == nil {
		t.Fatalf("committed conflicts: %s", out)
	}
	putFile(t, dir, "a", "1\nboth\n3\n")
	if out, err := shGit("add", "a"); err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if out, err := shGit("rm", "b"); err != nil {
		t.Fatalf("rm: %v\n%s", err, out)
	}
	if out, err := shGit("commit", "-m", "joined"); err != nil {
		t.Fatalf("commit: %v\n%s", err, out)
	}
	if got, want := hostGit(t, dir, "log", "-1", "--format=%P"), head+" "+hostGit(t, dir, "rev-parse", "side"); got != want {
		t.Errorf("parents %s, want %s", got, want)
	}
	if s := hostGit(t, dir, "status", "--porcelain"); s != "" {
		t.Errorf("status:\n%s", s)
	}
	if got := hostGit(t, dir, "show", "HEAD:a") + hostGit(t, dir, "show", "HEAD:z") + hostGit(t, dir, "ls-tree", "--name-only", "HEAD"); got != "1\nboth\n3z2a\nc\nz" {
		t.Errorf("result: %q", got)
	}
	hostGit(t, dir, "fsck", "--strict")
}

func TestGitPullMerges(t *testing.T) {
	origin := forkedRepo(t, map[string]string{"a": "1\n2\n3\n4\n"}, map[string]string{"a": "1\n2\n3\nmain\n"}, map[string]string{"b": "side\n"})
	dir := t.TempDir()
	hostGit(t, dir, "clone", "-q", "-c", "core.autocrlf=false", origin, ".")
	t.Chdir(dir)
	hostGit(t, dir, "config", "user.name", "t")
	hostGit(t, dir, "config", "user.email", "t@example.com")
	putFile(t, dir, "a", "mine\n2\n3\nmain\n")
	hostGit(t, dir, "commit", "-qam", "mine")
	hostGit(t, origin, "merge", "-q", "side", "-m", "in origin")
	if out, err := shGit("pull"); err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	if got := hostGit(t, dir, "log", "-1", "--format=%s", "--name-only"); !strings.HasPrefix(got, "Merge branch 'main' of ") {
		t.Errorf("log: %s", got)
	}
	if got := hostGit(t, dir, "show", "HEAD:a") + "|" + hostGit(t, dir, "show", "HEAD:b"); got != "mine\n2\n3\nmain|side" {
		t.Errorf("files: %q", got)
	}
	if s := hostGit(t, dir, "status", "--porcelain"); s != "" {
		t.Errorf("status:\n%s", s)
	}
	if out, err := shGit("pull", "origin", "main"); err != nil || !strings.Contains(out, "up to date") {
		t.Errorf("again: %v %s", err, out)
	}
	// A pull that only moves the branch, with a change in the way, leaves it.
	hostGit(t, dir, "reset", "-q", "--hard", "HEAD~1")
	hostGit(t, dir, "reset", "-q", "--hard", "HEAD~1")
	before := hostGit(t, dir, "rev-parse", "HEAD")
	putFile(t, dir, "a", "dirty\n")
	if out, err := shGit("pull"); err == nil || hostGit(t, dir, "rev-parse", "HEAD") != before {
		t.Errorf("pull over a change: %v\n%s", err, out)
	}
	hostGit(t, dir, "checkout", "-q", "a")
	if out, err := shGit("pull"); err != nil || hostGit(t, dir, "rev-parse", "HEAD") != hostGit(t, origin, "rev-parse", "main") {
		t.Errorf("fast-forward: %v\n%s", err, out)
	}
}

// Merges this repository's own merge commits again and compares each tree
// with the one the installed git makes (GIT_MERGE_REPLAY=1; it reads the
// history and writes only loose objects).
func TestGitMergeReplay(t *testing.T) {
	if os.Getenv("GIT_MERGE_REPLAY") == "" {
		t.Skip("set GIT_MERGE_REPLAY=1")
	}
	root := godeepRepo(t)
	r, err := git.PlainOpen(root)
	if err != nil {
		t.Fatal(err)
	}
	same, differ := 0, 0
	// The two merges write a database's pages differently: sqldiff compares
	// the rows.
	sameRows := func(a, b string) bool {
		files := hostGit(t, root, "diff", "--no-ext-diff", "--name-only", a, b)
		if files != "docs/progress.db" {
			return false
		}
		dir := t.TempDir()
		for n, rev := range map[string]string{"a": a, "b": b} {
			cmd := exec.Command("git", "show", rev+":"+files)
			cmd.Dir = root
			db, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			putFile(t, dir, n, string(db))
		}
		d, err := exec.Command("sqldiff", "--primarykey", filepath.Join(dir, "a"), filepath.Join(dir, "b")).CombinedOutput()
		if err != nil || len(d) > 0 {
			t.Logf("sqldiff: %v %.600s", err, d)
		}
		return err == nil && len(d) == 0
	}
	for _, line := range strings.Split(hostGit(t, root, "log", "--merges", "--format=%h %P"), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		ours, err1 := r.CommitObject(plumbing.NewHash(f[1]))
		theirs, err2 := r.CommitObject(plumbing.NewHash(f[2]))
		if err := errors.Join(err1, err2); err != nil {
			t.Fatal(err)
		}
		bases, err := ours.MergeBase(theirs)
		if err != nil {
			t.Fatal(err)
		}
		if len(bases) == 0 {
			cancel()
			continue
		}
		m := &treeMerge{ctx: ctx, s: r.Storer, labels: merge3.Labels{Ours: f[1], Theirs: f[2]}}
		start := time.Now()
		got, err := m.commits(ours, theirs, bases)
		cancel()
		if err != nil {
			t.Errorf("%s: %v", f[0], err)
			continue
		}
		cmd := exec.Command("git", "merge-tree", "--write-tree", "--no-messages", f[1], f[2])
		cmd.Dir = root
		b, gitErr := cmd.Output()
		want, _, _ := strings.Cut(string(b), "\n")
		note := ""
		if got.String() == want && (gitErr == nil) == (len(m.conflicts) == 0) {
			same++
			note = "same"
		} else if (gitErr == nil) == (len(m.conflicts) == 0) && sameRows(want, got.String()) {
			same++
			note = "same rows"
		} else {
			differ++
			note = "differs:\n" + hostGit(t, root, "diff", "--no-ext-diff", "--stat", want, got.String())
		}
		t.Logf("%s: %d bases, %d conflicts, git clean: %v, %v: %s", f[0], len(bases), len(m.conflicts), gitErr == nil, time.Since(start).Round(time.Millisecond), note)
	}
	t.Logf("%d merges like git's, %d not", same, differ)
}

// The same on a godeep volume, where the shell's git has its own file layer.
func TestGitMergeOnVolume(t *testing.T) {
	dir := forkedRepo(t, map[string]string{"a": "1\n2\n3\n4\n", "b": "b\n"}, map[string]string{"a": "one\n2\n3\n4\n", "b": "ours\n"}, map[string]string{"a": "1\n2\n3\nfour\n", "b": "theirs\n"})
	vol, err := hostdir.Open(dir)
	if err == nil {
		defer vol.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	ns := vfs.New(t.Context(), nil)
	ns.Mount("work", vol)
	run := func(args ...string) (string, error) {
		var buf bytes.Buffer
		env := Env{Out: &buf, FS: ns, Cwd: "/work"}
		err := gitCmd(t.Context(), env, nil, args)
		return buf.String(), err
	}
	if out, err := run("merge", "side"); err == nil || !strings.Contains(err.Error(), "1 conflicts") {
		t.Fatalf("merge: %v\n%s", err, out)
	}
	putFile(t, dir, "b", "both\n")
	for _, args := range [][]string{{"add", "b"}, {"commit", "-m", "joined"}} {
		if out, err := run(args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	if got := hostGit(t, dir, "show", "HEAD:a") + "|" + hostGit(t, dir, "show", "HEAD:b"); got != "one\n2\n3\nfour|both" {
		t.Errorf("%q", got)
	}
	if n := len(strings.Fields(hostGit(t, dir, "log", "-1", "--format=%P"))); n != 2 {
		t.Errorf("%d parents", n)
	}
	hostGit(t, dir, "fsck", "--strict")
}

// Executable files stay so in commits, and don't show as changed, on a
// volume that can't record it.
func TestGitExecutableOnVolume(t *testing.T) {
	dir := forkedRepo(t, map[string]string{"a": "a\n", "run.sh": "1\n"}, map[string]string{"a": "b\n"}, map[string]string{"new.sh": "2\n"})
	hostGit(t, dir, "update-index", "--chmod=+x", "run.sh")
	hostGit(t, dir, "commit", "-qm", "executable")
	hostGit(t, dir, "checkout", "-q", "side")
	hostGit(t, dir, "update-index", "--chmod=+x", "new.sh")
	hostGit(t, dir, "commit", "-qm", "executable")
	hostGit(t, dir, "checkout", "-q", "main")
	vol, err := hostdir.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	ns := vfs.New(t.Context(), nil)
	ns.Mount("work", vol)
	run := func(args ...string) string {
		t.Helper()
		var buf bytes.Buffer
		if err := gitCmd(t.Context(), Env{Out: &buf, FS: ns, Cwd: "/work"}, nil, args); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, buf.String())
		}
		return buf.String()
	}
	if s := run("status", "-s"); s != "" {
		t.Errorf("status: %s", s)
	}
	run("merge", "side")
	if s := run("status", "-s"); s != "" {
		t.Errorf("status after the merge: %s", s)
	}
	putFile(t, dir, "run.sh", "edited\n")
	run("commit", "-a", "-m", "edit")
	if got := hostGit(t, dir, "ls-tree", "HEAD", "run.sh", "new.sh", "a"); strings.Count(got, "100755") != 2 || strings.Count(got, "100644") != 1 {
		t.Errorf("modes:\n%s", got)
	}
}
