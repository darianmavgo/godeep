package godev

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"
)

func TestProgressTime(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 30, 0, 0, time.Local)
	for in, want := range map[string]string{
		"now": "2026-12-09 10:30", "today": "2026-12-09", "n/a": "n/a", "-": "",
		"2026-12-08": "2026-12-08", "2026-12-08 22:14": "2026-12-08 22:14", "2026-12-08T22:14": "2026-12-08 22:14",
	} {
		if got, err := progressTime(in, now); err != nil || got != want {
			t.Errorf("progressTime(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"yesterday", "12/08/2026", "2026-13-01"} {
		if _, err := progressTime(bad, now); err == nil {
			t.Errorf("progressTime(%q) accepted", bad)
		}
	}
}

func TestProgressSetAndCommitMessage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "docs", "progress.db")
	now := time.Date(2026, 12, 9, 10, 30, 0, 0, time.UTC)
	set := func(ch progressChange) bool {
		t.Helper()
		var changed bool
		if err := progressTx(path, true, func(db *sqlite3.Conn) (err error) {
			changed, err = progressSet(db, ch, now)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return changed
	}
	if !set(progressChange{driver: "drivers/apple/dcp", capability: "brightness", agent: "claude",
		fields: map[string]string{"started": "2026-12-08", "notes": "F1/F2 and dcp brightness. Not run on the Mac."}}) {
		t.Fatal("new row: no change")
	}
	if set(progressChange{driver: "drivers/apple/dcp", capability: "brightness", agent: "claude",
		fields: map[string]string{"started": "2026-12-08"}}) {
		t.Fatal("same value counted as a change")
	}
	set(progressChange{driver: "drivers/apple/dcp", capability: "IOMFB swaps", agent: "gemini",
		fields: map[string]string{"started": "2026-12-08", "parallels": "n/a", "native": "2026-12-08 22:14", "notes": "392 frames, all swaps complete."}})
	if !set(progressChange{driver: "drivers/apple/dcp", capability: "brightness", agent: "claude", fields: map[string]string{"parallels": "n/a"}}) {
		t.Fatal("parallels n/a: no change")
	}

	var events []Event
	rows := map[[2]string]Capability{}
	var all []Capability
	if err := progressTx(path, false, func(db *sqlite3.Conn) (err error) {
		if events, err = progressPending(db); err != nil {
			return err
		}
		all, err = progressList(db, "")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range all {
		rows[[2]string{c.Driver, c.Capability}] = c
	}
	// brightness: added, started, notes, parallels; IOMFB: added + 4
	if len(events) != 9 || len(all) != 2 {
		t.Fatalf("%d events, %d rows: %+v", len(events), len(all), events)
	}
	msg := progressMessage(events, rows, []string{"Co-Authored-By: X <x@example.com>"})
	subject, body, _ := strings.Cut(msg, "\n")
	if subject != "dcp: IOMFB swaps confirmed native (+1 more)" {
		t.Errorf("subject %q", subject)
	}
	for _, want := range []string{
		"drivers/apple/dcp / brightness (claude)\n  started:   2026-12-08 (new)\n  parallels: n/a (new)\n  F1/F2 and dcp brightness. Not run on the Mac.\n",
		"drivers/apple/dcp / IOMFB swaps (gemini)\n",
		"  native:    2026-12-08 22:14 (new)\n",
		"\nCo-Authored-By: X <x@example.com>\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}

	md := progressMarkdown(all)
	for _, want := range []string{
		"2 capabilities of 1 drivers and subsystems: 1 confirmed native, 0 seen on Parallels.",
		"## `drivers/apple/dcp`",
		"| IOMFB swaps | 2026-12-08 | n/a | 2026-12-08 22:14 | 392 frames, all swaps complete. |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
}

func TestProgressMessageSubjectLimit(t *testing.T) {
	var events []Event
	rows := map[[2]string]Capability{}
	for _, c := range []string{"alpha capability", "beta capability", "gamma capability", "delta capability"} {
		events = append(events, Event{Driver: "drivers/apple/smc", Capability: c, Field: "native", Agent: "grok"})
		rows[[2]string{"drivers/apple/smc", c}] = Capability{Driver: "drivers/apple/smc", Capability: c, Native: "2026-12-05"}
	}
	subject, _, _ := strings.Cut(progressMessage(events, rows, nil), "\n")
	if len(subject) > 90 || !strings.HasSuffix(subject, "more)") {
		t.Errorf("subject %q", subject)
	}
}

func TestPlatformSeed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "docs", "progress.db")
	var rows []PlatformCap
	if err := progressTx(path, true, func(db *sqlite3.Conn) (err error) {
		rows, err = platformList(db)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(platformSeed) {
		t.Fatalf("seeded %d, want %d", len(rows), len(platformSeed))
	}
	gaps := 0
	seen := map[string]bool{}
	for _, r := range rows {
		if seen[r.Capability] {
			t.Errorf("duplicate %s", r.Capability)
		}
		seen[r.Capability] = true
		for _, v := range []string{r.MacOS, r.Linux, r.Win11, r.GoDeep} {
			switch v {
			case "yes", "partial", "no":
			default:
				t.Errorf("%s has %q", r.Capability, v)
			}
		}
		if r.MacOS == "yes" && r.Linux == "yes" && r.Win11 == "yes" && r.GoDeep != "yes" {
			gaps++
		}
	}
	for _, name := range []string{"volume", "media play pause", "calendar", "notifications", "video playback"} {
		if !seen[name] {
			t.Errorf("missing %s", name)
		}
	}
	md := platformMarkdown(rows)
	if !strings.Contains(md, "## Platforms") || !strings.Contains(md, strconv.Itoa(gaps)+" of these") {
		t.Fatalf("markdown gaps %d:\n%s", gaps, md)
	}
	if err := progressTx(path, true, func(db *sqlite3.Conn) error {
		return platformSet(db, "notifications", "partial", "a list exists, nothing posts yet")
	}); err != nil {
		t.Fatal(err)
	}
	if err := progressTx(path, true, func(db *sqlite3.Conn) (err error) {
		rows, err = platformList(db)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Capability == "notifications" && (r.GoDeep != "partial" || r.Notes != "a list exists, nothing posts yet") {
			t.Fatalf("set did not stick: %+v", r)
		}
	}
	if err := progressTx(path, true, func(db *sqlite3.Conn) error {
		return platformSet(db, "not a capability", "yes", "")
	}); err == nil {
		t.Fatal("unknown capability accepted")
	}
	doc := progressDocument(nil, rows)
	if !strings.Contains(doc, "## Platforms") || !strings.Contains(doc, "notifications") {
		t.Fatal("document dropped the platform section")
	}
}

func TestFirstSentenceAndWrap(t *testing.T) {
	if s := firstSentence("IOMFB ready in 560 ms. The desktop drew."); s != "IOMFB ready in 560 ms" {
		t.Errorf("%q", s)
	}
	if s := firstSentence(strings.Repeat("x", 100)); len(s) != 60 {
		t.Errorf("len %d", len(s))
	}
	w := wrap("one two three four", "  ", 10)
	if w != "  one two\n  three\n  four\n" {
		t.Errorf("%q", w)
	}
}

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
	path := filepath.Join(root, "docs", "progress.db")
	r := &Run{ctx: t.Context(), root: root}
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	set := func(capability string) {
		t.Helper()
		at = at.Add(time.Minute)
		if err := progressTx(path, true, func(db *sqlite3.Conn) error {
			_, err := progressSet(db, progressChange{driver: "apps/sh", capability: capability, agent: "claude",
				fields: map[string]string{"notes": "It works."}}, at)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	writeMD := func() error {
		return os.WriteFile(filepath.Join(root, "docs", "Progress.md"), []byte(at.String()), 0o644)
	}
	commit := func() error { return progressCommit(r, path, nil, false, writeMD) }
	subject := func() string { return git("log", "-1", "--format=%s") }
	pending := func() (n int) {
		t.Helper()
		if err := progressTx(path, false, func(db *sqlite3.Conn) error {
			ev, err := progressPending(db)
			n = len(ev)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}

	set("first") // no commit yet
	if err := commit(); err != nil {
		t.Fatal(err)
	}
	if got := subject(); got != "sh: first: It works" || pending() != 0 {
		t.Fatalf("subject %q, %d pending", got, pending())
	}

	// Another thread commits its row with plain git, and it is merged here.
	git("checkout", "-q", "-b", "other")
	set("theirs")
	git("commit", "-qam", "their own title")
	git("checkout", "-q", "main")
	git("commit", "-q", "--allow-empty", "-m", "meanwhile")
	git("merge", "-q", "--no-edit", "other")
	if pending() == 0 {
		t.Fatal("the merge brought no pending rows: nothing to test")
	}
	if err := commit(); err == nil {
		t.Fatalf("nothing new, yet it committed %q", subject())
	}

	set("mine")
	if err := commit(); err != nil {
		t.Fatal(err)
	}
	if got := git("log", "-1", "--format=%B"); !strings.HasPrefix(got, "sh: mine: It works\n") || strings.Contains(got, "theirs") {
		t.Fatalf("message:\n%s", got)
	}
	if n := pending(); n != 0 {
		t.Fatalf("%d rows still marked pending", n)
	}
}
