package sqlitemerge

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Fatalf("git rev-parse: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func requireTools(t *testing.T) {
	t.Helper()
	for _, bin := range []string{"sqldiff", "sqlite3", "git"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not in PATH: %v", bin, err)
		}
	}
}

func runSQL(t *testing.T, db, sql string) string {
	t.Helper()
	cmd := exec.Command("sqlite3", db, sql)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sqlite3 %s: %v\n%s", sql, err, out)
	}
	return strings.TrimSpace(string(out))
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Bot",
		"GIT_AUTHOR_EMAIL=bot@example.com",
		"GIT_COMMITTER_NAME=Bot",
		"GIT_COMMITTER_EMAIL=bot@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// gitBash returns a bash/sh that can run tools/*.sh via exec.Command.
// On Windows, Git's bash is required; the WindowsApps WSL stub is skipped.
func gitBash(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		if p, err := exec.LookPath("bash"); err == nil {
			return p
		}
		if p, err := exec.LookPath("sh"); err == nil {
			return p
		}
		t.Fatal("bash/sh not in PATH")
	}
	candidates := []string{
		`C:\Program Files\Git\bin\bash.exe`,
		`C:\Program Files\Git\usr\bin\bash.exe`,
		`C:\Program Files\Git\bin\sh.exe`,
		`C:\Program Files\Git\usr\bin\sh.exe`,
	}
	if p, err := exec.LookPath("bash"); err == nil {
		lower := strings.ToLower(p)
		if !strings.Contains(lower, "windowsapps") {
			return p
		}
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	t.Fatal("Git for Windows bash not found (needed to run sqlite-*.sh)")
	return ""
}

// mergeDriver configures git's merge.sqlite.driver.
// On Windows use bare `sh` (no spaces): quoted "C:/Program Files/..." is
// split by git's spawn ("cannot spawn C:/Program").
func mergeDriver(script string) string {
	script = filepath.ToSlash(script)
	if runtime.GOOS == "windows" {
		return "sh " + script + " %O %A %B %P"
	}
	return script + " %O %A %B %P"
}

// TestSQLiteMergeProgressDB exercises tools/sqlite-merge.sh through a real
// git 3-way merge of two bots updating disjoint capabilities AND disjoint
// columns of a shared capability on a real copy of docs/progress.db (with
// colliding events.id autoincrement keys).
func TestSQLiteMergeProgressDB(t *testing.T) {
	requireTools(t)
	root := repoRoot(t)
	driver := filepath.Join(root, "tools", "sqlite-merge.sh")
	srcDB := filepath.Join(root, "docs", "progress.db")

	work := t.TempDir()
	runGit(t, work, "init", "-b", "main")
	runGit(t, work, "config", "merge.sqlite.name", "SQLite 3-way row merge using sqldiff")
	runGit(t, work, "config", "merge.sqlite.driver", mergeDriver(driver))

	if err := os.WriteFile(filepath.Join(work, ".gitattributes"), []byte("*.db -text merge=sqlite\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(srcDB)
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(work, "progress.db")
	if err := os.WriteFile(dbPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, work, "add", ".gitattributes", "progress.db")
	runGit(t, work, "commit", "-m", "base")

	baseEvents := runSQL(t, dbPath, "SELECT COUNT(*) FROM events;")

	// Branch A (claude): adds a new capability and updates parallels on an existing row.
	runGit(t, work, "checkout", "-b", "bot-claude")
	runSQL(t, dbPath, `
		INSERT INTO capabilities(driver, capability, started, parallels, native, notes, updated)
		VALUES('bot/claude', 'merge test', '2026-12-14 12:00', '2026-12-14 12:01', '', 'claude row', '2026-12-14T12:01:00Z');
		INSERT INTO events(at, agent, driver, capability, field, value, committed)
		VALUES('2026-12-14T12:01:00Z', 'claude', 'bot/claude', 'merge test', 'added', '1', '2026-12-14T12:01:00Z');
	`)
	runGit(t, work, "commit", "-am", "claude update")

	// Branch B (gemini) from main: adds a different capability (allocating the SAME events.id!).
	runGit(t, work, "checkout", "main")
	runGit(t, work, "checkout", "-b", "bot-gemini")
	runSQL(t, dbPath, `
		INSERT INTO capabilities(driver, capability, started, parallels, native, notes, updated)
		VALUES('bot/gemini', 'merge test', '2026-12-14 12:00', '', '2026-12-14 12:02', 'gemini row', '2026-12-14T12:02:00Z');
		INSERT INTO events(at, agent, driver, capability, field, value, committed)
		VALUES('2026-12-14T12:02:00Z', 'gemini', 'bot/gemini', 'merge test', 'added', '1', '2026-12-14T12:02:00Z');
	`)
	runGit(t, work, "commit", "-am", "gemini update")

	// Merge bot-claude into bot-gemini: must merge cleanly via sqldiff.
	runGit(t, work, "merge", "--no-edit", "bot-claude")

	gotClaude := runSQL(t, dbPath, "SELECT notes FROM capabilities WHERE driver='bot/claude' AND capability='merge test';")
	gotGemini := runSQL(t, dbPath, "SELECT notes FROM capabilities WHERE driver='bot/gemini' AND capability='merge test';")
	if gotClaude != "claude row" || gotGemini != "gemini row" {
		t.Fatalf("merged rows mismatch: claude=%q gemini=%q", gotClaude, gotGemini)
	}
	afterEvents := runSQL(t, dbPath, "SELECT COUNT(*) FROM events;")
	if afterEvents == baseEvents {
		t.Fatalf("expected events count to grow by 2, still %s", afterEvents)
	}
	if chk := runSQL(t, dbPath, "PRAGMA integrity_check;"); chk != "ok" {
		t.Fatalf("integrity_check = %q", chk)
	}
}

// TestSQLiteDiffProgressDB runs tools/sqlite-diff.sh the way git's
// GIT_EXTERNAL_DIFF would, and checks it prints a primary-key INSERT for a
// real change to a copy of docs/progress.db.
func TestSQLiteDiffProgressDB(t *testing.T) {
	requireTools(t)
	root := repoRoot(t)
	bash := gitBash(t)
	diffTool := filepath.Join(root, "tools", "sqlite-diff.sh")
	srcDB := filepath.Join(root, "docs", "progress.db")

	dir := t.TempDir()
	oldDB := filepath.Join(dir, "old.db")
	newDB := filepath.Join(dir, "new.db")
	raw, err := os.ReadFile(srcDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldDB, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newDB, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	runSQL(t, newDB, `
		INSERT INTO capabilities(driver, capability, started, parallels, native, notes, updated)
		VALUES('bot/diff', 'sqldiff', '2026-12-15 11:00', 'n/a', 'n/a', 'diff test', '2026-12-15T16:00:00Z');
	`)

	cmd := exec.Command(bash, diffTool, "progress.db", oldDB, "oldhex", "100644", newDB, "newhex", "100644")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sqlite-diff.sh: %v\n%s", err, out)
	}
	text := string(out)
	if !strings.Contains(text, "INSERT INTO capabilities") || !strings.Contains(text, "bot/diff") {
		t.Fatalf("diff missing expected INSERT:\n%s", text)
	}
}
