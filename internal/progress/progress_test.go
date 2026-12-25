package progress

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/hostdir"
	"godeep/kernel/vfs"
)

func TestProgressTime(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 30, 0, 0, time.Local)
	for in, want := range map[string]string{
		"now": "2026-12-09 10:30", "today": "2026-12-09", "n/a": "n/a", "-": "",
		"2026-12-08": "2026-12-08", "2026-12-08 22:14": "2026-12-08 22:14", "2026-12-08T22:14": "2026-12-08 22:14",
	} {
		if got, err := milestone(in, now); err != nil || got != want {
			t.Errorf("milestone(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"yesterday", "12/08/2026", "2026-13-01"} {
		if _, err := milestone(bad, now); err == nil {
			t.Errorf("milestone(%q) accepted", bad)
		}
	}
}

func TestProgressSetAndCommitMessage(t *testing.T) {
	vol := tempVolume(t)
	now := time.Date(2026, 12, 9, 10, 30, 0, 0, time.UTC)
	set := func(ch change) bool {
		t.Helper()
		var changed bool
		if err := Tx(vol, DB, true, func(db *sqlite3.Conn) (err error) {
			changed, err = set(db, ch, now)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return changed
	}
	if !set(change{driver: "drivers/apple/dcp", capability: "brightness", agent: "claude",
		fields: map[string]string{"started": "2026-12-08", "notes": "F1/F2 and dcp brightness. Not run on the Mac."}}) {
		t.Fatal("new row: no change")
	}
	if set(change{driver: "drivers/apple/dcp", capability: "brightness", agent: "claude",
		fields: map[string]string{"started": "2026-12-08"}}) {
		t.Fatal("same value counted as a change")
	}
	set(change{driver: "drivers/apple/dcp", capability: "IOMFB swaps", agent: "gemini",
		fields: map[string]string{"started": "2026-12-08", "parallels": "n/a", "native": "2026-12-08 22:14", "notes": "392 frames, all swaps complete."}})
	if !set(change{driver: "drivers/apple/dcp", capability: "brightness", agent: "claude", fields: map[string]string{"parallels": "n/a"}}) {
		t.Fatal("parallels n/a: no change")
	}

	var events []Event
	rows := map[[2]string]Capability{}
	var all []Capability
	if err := Tx(vol, DB, false, func(db *sqlite3.Conn) (err error) {
		if events, err = pending(db); err != nil {
			return err
		}
		all, err = list(db, "")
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
	msg := message(events, rows, []string{"Co-Authored-By: X <x@example.com>"})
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

	md := markdown(all)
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
	subject, _, _ := strings.Cut(message(events, rows, nil), "\n")
	if len(subject) > 90 || !strings.HasSuffix(subject, "more)") {
		t.Errorf("subject %q", subject)
	}
}

func tempVolume(t *testing.T) vfs.Volume {
	t.Helper()
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { vol.Close() })
	return vol
}

func TestPlatformSeed(t *testing.T) {
	vol := tempVolume(t)
	var rows []PlatformCap
	if err := Tx(vol, DB, true, func(db *sqlite3.Conn) (err error) {
		rows, err = platformList(db)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if want := len(platformSeed) + len(osSeed); len(rows) != want {
		t.Fatalf("seeded %d, want %d (a name twice in the seeds?)", len(rows), want)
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
	if err := Tx(vol, DB, true, func(db *sqlite3.Conn) error {
		return platformSet(db, "notifications", "partial", "a list exists, nothing posts yet", "2026-12-16")
	}); err != nil {
		t.Fatal(err)
	}
	if err := Tx(vol, DB, true, func(db *sqlite3.Conn) (err error) {
		rows, err = platformList(db)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Capability == "notifications" && (r.GoDeep != "partial" || r.Notes != "a list exists, nothing posts yet" || r.Native != "2026-12-16") {
			t.Fatalf("set did not stick: %+v", r)
		}
	}
	if err := Tx(vol, DB, true, func(db *sqlite3.Conn) error {
		return platformSet(db, "not a capability", "yes", "", "")
	}); err == nil {
		t.Fatal("unknown capability accepted")
	}
	doc := document(nil, rows)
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

func TestPlatformCounts(t *testing.T) {
	areas, all := platformCounts([]PlatformCap{
		{Area: "files", MacOS: "yes", Linux: "yes", GoDeep: "yes", Native: "2026-12-05"},
		{Area: "files", MacOS: "yes", Linux: "yes", GoDeep: "yes"},
		{Area: "boot", MacOS: "yes", Linux: "yes", GoDeep: "partial", Native: "2026-12-05"},
		{Area: "boot", MacOS: "yes", Linux: "yes", GoDeep: "no"},
		{Area: "keys", MacOS: "yes", Linux: "partial", GoDeep: "yes"}, // not on both
	})
	if len(areas) != 2 || areas[0] != (platformCount{"boot", 0, 0, 1, 2}) || areas[1] != (platformCount{"files", 1, 1, 0, 2}) {
		t.Errorf("areas %+v", areas)
	}
	if all != (platformCount{"all", 1, 1, 1, 4}) {
		t.Errorf("all %+v", all)
	}
	if got, want := all.bar(), "█████▓▓▓▓▓▒▒▒▒▒░░░░░"; got != want {
		t.Errorf("bar %s, want %s", got, want)
	}
}
