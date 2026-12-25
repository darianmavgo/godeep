// Package progress is the progress table: docs/progress.db, one row per driver (or subsystem)
// and capability, with three milestones each: when work on it started,
// when it first ran on Parallels, when a native boot of the Mac confirmed
// it. Every change is also an event; `godev progress commit` makes the
// commit message from the events since the last commit. docs/Progress.md
// is generated from the table (never edit it by hand). It replaced the
// append-only docs/TargetMyMacProgress.log on 2026-12-09; the old log
// stays as history and the pre-commit hook still guards it.
//
//	godev progress set DRIVER CAPABILITY [--started T] [--parallels T] [--native T] [--notes TEXT] [--agent NAME]
//	godev progress ls [DRIVER]
//	godev progress platforms
//	godev progress platform set CAPABILITY [--godeep yes|partial|no] [--native YYYY-MM-DD|none] [--notes TEXT]
//	godev progress message           the commit message the pending changes make
//	godev progress commit [--trailer LINE]... [--dry-run]
//	godev progress md [--check]
//
// T is now, YYYY-MM-DD, "YYYY-MM-DD HH:MM" (local time), n/a (doesn't
// apply: a Mac-only driver on Parallels), or - (clear it).
package progress

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
	"godeep/pkg/sqlvfs"
)

const (
	DB = "docs/progress.db"
	MD = "docs/Progress.md"
)

const schema = `
CREATE TABLE IF NOT EXISTS capabilities (
	driver     TEXT NOT NULL,              -- drivers/apple/dcp, or a subsystem: kernel/wm, board/applem1/smp
	capability TEXT NOT NULL,              -- what it does: "IOMFB swaps", "brightness"
	started    TEXT NOT NULL DEFAULT '',   -- work on it began: YYYY-MM-DD[ HH:MM], local time
	parallels  TEXT NOT NULL DEFAULT '',   -- first seen working on Parallels; n/a if it can't run there
	native     TEXT NOT NULL DEFAULT '',   -- confirmed by a native boot of the Mac; n/a if it can't run there
	notes      TEXT NOT NULL DEFAULT '',   -- evidence, what's left
	updated    TEXT NOT NULL,
	PRIMARY KEY (driver, capability)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS events (
	id         INTEGER PRIMARY KEY,
	at         TEXT NOT NULL,              -- RFC 3339
	agent      TEXT NOT NULL,              -- claude, gemini, grok, or a person
	driver     TEXT NOT NULL,
	capability TEXT NOT NULL,
	field      TEXT NOT NULL,              -- added, started, parallels, native, notes
	value      TEXT NOT NULL,
	committed  TEXT                        -- when godev progress commit took it; NULL: pending
);
DROP VIEW IF EXISTS pending;
CREATE VIEW pending AS SELECT * FROM events WHERE committed IS NULL ORDER BY id;
CREATE TABLE IF NOT EXISTS platform_caps (
	capability TEXT NOT NULL PRIMARY KEY, -- short name: "volume", "calendar"
	area       TEXT NOT NULL,             -- tray, keys, media, desktop, files, network...
	macos      TEXT NOT NULL,             -- yes, partial, no
	linux      TEXT NOT NULL,
	win11      TEXT NOT NULL,
	godeep     TEXT NOT NULL,
	notes      TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS platform_seen (
	capability TEXT NOT NULL PRIMARY KEY, -- of platform_caps
	native     TEXT NOT NULL              -- the day it was first seen working on the Mac: YYYY-MM-DD
) WITHOUT ROWID;
DROP VIEW IF EXISTS platform_gaps;
CREATE VIEW platform_gaps AS
	SELECT capability, area, macos, linux, win11, godeep, notes
	FROM platform_caps
	WHERE macos = 'yes' AND linux = 'yes' AND win11 = 'yes' AND godeep != 'yes'
	ORDER BY area, capability;`

var milestones = []string{"started", "parallels", "native"}

// Tx opens the progress database at path in vol (made if missing, for
// writing) and runs fn in one transaction.
func Tx(vol vfs.Volume, name string, write bool, fn func(*sqlite3.Conn) error) error {
	if write {
		w, ok := vol.(vfs.Writable)
		if !ok || !vfs.IsWritable(vol) {
			return fmt.Errorf("%s: %w", name, vfs.ErrReadOnly)
		}
		if dir := path.Dir(name); dir != "." {
			if _, err := fs.Stat(vol, dir); errors.Is(err, fs.ErrNotExist) {
				if err := w.Mkdir(dir); err != nil {
					return err
				}
			}
		}
	} else if _, err := fs.Stat(vol, name); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	v, err := sqlvfs.Register(vol)
	if err != nil {
		return err
	}
	defer v.Close()
	uri := v.URI(name)
	if !write {
		uri += "&mode=ro"
	}
	db, err := sqlite3.Open(uri)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.BusyTimeout(10 * time.Second); err != nil {
		return err
	}
	begin := "BEGIN"
	if write {
		begin = "BEGIN IMMEDIATE"
	}
	if err := db.Exec(begin); err != nil {
		return err
	}
	if write {
		err = db.Exec(schema)
		if err == nil {
			err = seedPlatforms(db)
		}
	}
	if err == nil {
		err = fn(db)
	}
	if err != nil {
		db.Exec("ROLLBACK")
		return err
	}
	return db.Exec("COMMIT")
}

// milestone turns a milestone argument into what's stored.
func milestone(s string, now time.Time) (string, error) {
	s = strings.TrimSpace(s)
	switch strings.ToLower(s) {
	case "now":
		return now.Format("2006-01-02 15:04"), nil
	case "today":
		return now.Format("2006-01-02"), nil
	case "n/a", "na":
		return "n/a", nil
	case "-", "":
		return "", nil
	}
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, now.Location()); err == nil {
			if layout == "2006-01-02" {
				return t.Format("2006-01-02"), nil
			}
			return t.Format("2006-01-02 15:04"), nil
		}
	}
	return "", fmt.Errorf("bad time %q (now, today, YYYY-MM-DD, \"YYYY-MM-DD HH:MM\", n/a or -)", s)
}

// Capability is one row.
type Capability struct {
	Driver, Capability         string
	Started, Parallels, Native string
	Notes, Updated             string
}

func (c Capability) field(name string) string {
	switch name {
	case "started":
		return c.Started
	case "parallels":
		return c.Parallels
	case "native":
		return c.Native
	}
	return c.Notes
}

// change is one `progress set`: the fields given (nil: leave it).
type change struct {
	driver, capability, agent string
	fields                    map[string]string // started, parallels, native, notes
}

// set applies ch and records an event per field that changed. It
// reports whether anything did.
func set(db *sqlite3.Conn, ch change, now time.Time) (bool, error) {
	if ch.driver == "" || ch.capability == "" {
		return false, errors.New("driver and capability are required")
	}
	if ch.agent == "" {
		ch.agent = "unknown"
	}
	cur, found, err := get(db, ch.driver, ch.capability)
	if err != nil {
		return false, err
	}
	stamp := now.UTC().Format(time.RFC3339)
	event := func(field, value string) error {
		return execSQL(db, `INSERT INTO events (at, agent, driver, capability, field, value) VALUES (?, ?, ?, ?, ?, ?)`,
			stamp, ch.agent, ch.driver, ch.capability, field, value)
	}
	changed := false
	if !found {
		if err := execSQL(db, `INSERT INTO capabilities (driver, capability, updated) VALUES (?, ?, ?)`, ch.driver, ch.capability, stamp); err != nil {
			return false, err
		}
		if err := event("added", ""); err != nil {
			return false, err
		}
		changed = true
	}
	for _, f := range append(append([]string{}, milestones...), "notes") {
		v, ok := ch.fields[f]
		if !ok || v == cur.field(f) {
			continue
		}
		if err := execSQL(db, `UPDATE capabilities SET `+f+` = ?, updated = ? WHERE driver = ? AND capability = ?`, v, stamp, ch.driver, ch.capability); err != nil {
			return false, err
		}
		if err := event(f, v); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

func execSQL(db *sqlite3.Conn, sql string, args ...string) error {
	st, _, err := db.Prepare(sql)
	if err != nil {
		return err
	}
	defer st.Close()
	for i, a := range args {
		st.BindText(i+1, a)
	}
	return st.Exec()
}

const capCols = `driver, capability, started, parallels, native, notes, updated`

func scanCap(st *sqlite3.Stmt) Capability {
	return Capability{st.ColumnText(0), st.ColumnText(1), st.ColumnText(2), st.ColumnText(3), st.ColumnText(4), st.ColumnText(5), st.ColumnText(6)}
}

func get(db *sqlite3.Conn, driver, capability string) (Capability, bool, error) {
	st, _, err := db.Prepare(`SELECT ` + capCols + ` FROM capabilities WHERE driver = ? AND capability = ?`)
	if err != nil {
		return Capability{}, false, err
	}
	defer st.Close()
	st.BindText(1, driver)
	st.BindText(2, capability)
	if st.Step() {
		return scanCap(st), true, nil
	}
	return Capability{}, false, st.Err()
}

func list(db *sqlite3.Conn, driver string) ([]Capability, error) {
	q := `SELECT ` + capCols + ` FROM capabilities`
	if driver != "" {
		q += ` WHERE driver = ?`
	}
	st, _, err := db.Prepare(q + ` ORDER BY driver, capability`)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	if driver != "" {
		st.BindText(1, driver)
	}
	var out []Capability
	for st.Step() {
		out = append(out, scanCap(st))
	}
	return out, st.Err()
}

// Event is one recorded change.
type Event struct {
	ID                        int64
	At, Agent                 string
	Driver, Capability, Field string
	Value                     string
}

func pending(db *sqlite3.Conn) ([]Event, error) {
	return events(db, "WHERE committed IS NULL")
}

func events(db *sqlite3.Conn, where string) ([]Event, error) {
	st, _, err := db.Prepare("SELECT id, at, agent, driver, capability, field, value FROM events " + where + " ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer st.Close()
	var out []Event
	for st.Step() {
		out = append(out, Event{st.ColumnInt64(0), st.ColumnText(1), st.ColumnText(2), st.ColumnText(3), st.ColumnText(4), st.ColumnText(5), st.ColumnText(6)})
	}
	return out, st.Err()
}

// key is what an event says, without its id: a merge numbers the other
// side's events anew.
func (e Event) key() Event { e.ID = 0; return e }

// eventsInGit are the events in the progress database of the last commit,
// and of the commit being merged if a merge is under way.
func eventsInGit(git Git) (map[Event]bool, error) {
	in := map[Event]bool{}
	for _, rev := range []string{"HEAD", "MERGE_HEAD"} {
		b, err := git.File(rev, DB)
		if errors.Is(err, fs.ErrNotExist) {
			continue // no such commit, or no database in it
		}
		if err != nil {
			return nil, fmt.Errorf("%s in %s: %w", DB, rev, err)
		}
		vol := memfs.New("git")
		if err := vol.WriteFile("progress.db", b); err != nil {
			return nil, err
		}
		if err := Tx(vol, "progress.db", false, func(db *sqlite3.Conn) error {
			events, err := events(db, "")
			for _, e := range events {
				in[e.key()] = true
			}
			return err
		}); err != nil {
			return nil, fmt.Errorf("%s in %s: %w", DB, rev, err)
		}
	}
	return in, nil
}

// shortDriver is a driver's last path element: drivers/apple/dcp → dcp.
func shortDriver(d string) string { return d[strings.LastIndex(d, "/")+1:] }

// message is the commit message for pending events: a subject
// that strings the changed capabilities together, then one paragraph per
// capability with its milestones and notes as they now are.
func message(events []Event, rows map[[2]string]Capability, trailers []string) string {
	type item struct {
		key    [2]string
		fields []string
		agents []string
	}
	var items []*item
	byKey := map[[2]string]*item{}
	for _, e := range events {
		k := [2]string{e.Driver, e.Capability}
		it := byKey[k]
		if it == nil {
			it = &item{key: k}
			byKey[k] = it
			items = append(items, it)
		}
		if !contains(it.fields, e.Field) {
			it.fields = append(it.fields, e.Field)
		}
		if !contains(it.agents, e.Agent) {
			it.agents = append(it.agents, e.Agent)
		}
	}
	milestone := map[string]string{"added": "added", "started": "started", "parallels": "on Parallels", "native": "confirmed native", "notes": "notes"}
	// The subject names each capability with its news: a milestone reached
	// on Parallels or the Mac first, else the notes' first sentence, else
	// "started" or "added".
	phrase := func(it *item) string {
		r, name := rows[it.key], shortDriver(it.key[0])+": "+it.key[1]
		for _, f := range []string{"native", "parallels"} {
			if v := r.field(f); contains(it.fields, f) && v != "" && v != "n/a" {
				return name + " " + milestone[f]
			}
		}
		if contains(it.fields, "notes") || contains(it.fields, "added") {
			if n := firstSentence(r.Notes); n != "" {
				return name + ": " + n
			}
		}
		for _, f := range []string{"started", "added"} {
			if contains(it.fields, f) {
				return name + " " + milestone[f]
			}
		}
		return name + " updated"
	}
	rank := func(it *item) int {
		r := rows[it.key]
		for i, f := range []string{"native", "parallels"} {
			if v := r.field(f); contains(it.fields, f) && v != "" && v != "n/a" {
				return i
			}
		}
		return 2
	}
	sort.SliceStable(items, func(i, j int) bool { return rank(items[i]) < rank(items[j]) })
	var subject string
	for i, it := range items {
		p := phrase(it)
		if i == 0 {
			subject = p
			continue
		}
		if len(subject)+2+len(p) > 72 {
			subject += fmt.Sprintf(" (+%d more)", len(items)-i)
			break
		}
		subject += "; " + p
	}
	if len(subject) > 72 && len(items) == 1 {
		subject = subject[:69] + "..."
	}
	var b strings.Builder
	b.WriteString(subject + "\n")
	for _, it := range items {
		r := rows[it.key]
		fmt.Fprintf(&b, "\n%s / %s (%s)\n", it.key[0], it.key[1], strings.Join(it.agents, ", "))
		for _, f := range milestones {
			if v := r.field(f); v != "" {
				mark := ""
				if contains(it.fields, f) {
					mark = " (new)"
				}
				fmt.Fprintf(&b, "  %-10s %s%s\n", f+":", v, mark)
			}
		}
		if r.Notes != "" {
			b.WriteString(wrap(r.Notes, "  ", 72))
		}
	}
	if len(trailers) > 0 {
		b.WriteString("\n" + strings.Join(trailers, "\n") + "\n")
	}
	return b.String()
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// firstSentence is notes up to its first ". " or newline, at most 60 bytes.
func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\n"); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, ". "); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSuffix(s, ".")
	if len(s) > 60 {
		s = strings.TrimSpace(s[:57]) + "..."
	}
	return s
}

// wrap breaks text into lines of at most width bytes, each with prefix.
func wrap(text, prefix string, width int) string {
	var b strings.Builder
	for _, para := range strings.Split(text, "\n") {
		line := prefix
		for _, w := range strings.Fields(para) {
			if len(line) > len(prefix) && len(line)+1+len(w) > width {
				b.WriteString(line + "\n")
				line = prefix
			}
			if len(line) > len(prefix) {
				line += " "
			}
			line += w
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// markdown renders the table as docs/Progress.md.
func markdown(rows []Capability) string {
	var b strings.Builder
	b.WriteString("# godeep progress, by driver and capability\n\n")
	b.WriteString("Generated from `docs/progress.db` by `godev progress md`. **Don't edit this file**: change a row with `godev progress set` (`docs/Progress.md` is rewritten each time) and commit with `godev progress commit`. The append-only log before 2026-12-09 is `docs/TargetMyMacProgress.log`. The Platforms section compares macOS, Linux and Windows 11 with godeep (`godev progress platforms`).\n\n")
	b.WriteString("Times are local (`YYYY-MM-DD HH:MM`, or a day). **Started**: work on it began. **Parallels**: first seen working on Parallels. **Native**: confirmed by a native boot of the Mac (a log, a photo, ssh). `n/a`: it can't run there. Empty: not yet.\n\n")
	native, parallels := 0, 0
	for _, r := range rows {
		if r.Native != "" && r.Native != "n/a" {
			native++
		}
		if r.Parallels != "" && r.Parallels != "n/a" {
			parallels++
		}
	}
	drivers := map[string]bool{}
	for _, r := range rows {
		drivers[r.Driver] = true
	}
	fmt.Fprintf(&b, "%d capabilities of %d drivers and subsystems: %d confirmed native, %d seen on Parallels.\n", len(rows), len(drivers), native, parallels)
	names := make([]string, 0, len(drivers))
	for d := range drivers {
		names = append(names, d)
	}
	sort.Strings(names)
	cell := func(s string) string {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "|", `\|`)
		return s
	}
	for _, d := range names {
		fmt.Fprintf(&b, "\n## `%s`\n\n| Capability | Started | Parallels | Native | Notes |\n|---|---|---|---|---|\n", d)
		for _, r := range rows {
			if r.Driver == d {
				fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", cell(r.Capability), cell(r.Started), cell(r.Parallels), cell(r.Native), cell(r.Notes))
			}
		}
	}
	return b.String()
}

// document is docs/Progress.md: the capability tables, then the
// platform comparison when that table exists.
func document(rows []Capability, plats []PlatformCap) string {
	s := markdown(rows)
	if len(plats) > 0 {
		s += platformMarkdown(plats)
	}
	return s
}

func loadDocument(vol vfs.Volume, dbPath string, write bool) (string, error) {
	var rows []Capability
	var plats []PlatformCap
	err := Tx(vol, dbPath, write, func(db *sqlite3.Conn) (err error) {
		rows, err = list(db, "")
		if err != nil {
			return err
		}
		plats, err = platformList(db)
		return err
	})
	if err != nil {
		return "", err
	}
	return document(rows, plats), nil
}

// ---- the command ----

// A Repo is the repository whose progress table a command works on.
type Repo struct {
	Vol   vfs.Volume
	Dir   string // its top in Vol
	Git   Git    // for message and commit
	Out   io.Writer
	Agent string // who `set` is for when it doesn't say
	Now   func() time.Time
}

// Git is what the commands need of git.
type Git interface {
	// File is a file as committed in rev; fs.ErrNotExist if there is no
	// such revision, or no such file in it.
	File(rev, name string) ([]byte, error)
	Add(names ...string) error
	Commit(message string) error
}

func (r *Repo) writeMD() error {
	doc, err := loadDocument(r.Vol, path.Join(r.Dir, DB), true)
	if err != nil {
		return err
	}
	w, ok := r.Vol.(vfs.Writable)
	if !ok {
		return vfs.ErrReadOnly
	}
	return w.WriteFile(path.Join(r.Dir, MD), []byte(doc))
}

const usage = "usage: godev progress set|ls|platforms|platform|md|message|commit"

// Run runs `godev progress ARGS`.
func (r *Repo) Run(args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	dbPath, mdPath := path.Join(r.Dir, DB), path.Join(r.Dir, MD)
	switch args[0] {
	case "set":
		ch := change{fields: map[string]string{}, agent: r.Agent}
		var pos []string
		now := r.Now()
		for i := 1; i < len(args); i++ {
			a := args[i]
			if !strings.HasPrefix(a, "--") {
				pos = append(pos, a)
				continue
			}
			name, val, ok := strings.Cut(strings.TrimPrefix(a, "--"), "=")
			if !ok {
				if i+1 >= len(args) {
					return fmt.Errorf("%s needs a value", a)
				}
				i++
				val = args[i]
			}
			switch name {
			case "started", "parallels", "native":
				t, err := milestone(val, now)
				if err != nil {
					return fmt.Errorf("--%s: %w", name, err)
				}
				ch.fields[name] = t
			case "notes":
				ch.fields["notes"] = strings.TrimSpace(val)
			case "agent":
				ch.agent = val
			default:
				return fmt.Errorf("unknown flag %s", a)
			}
		}
		if len(pos) != 2 {
			return errors.New("usage: godev progress set DRIVER CAPABILITY [--started T] [--parallels T] [--native T] [--notes TEXT] [--agent NAME]")
		}
		ch.driver, ch.capability = strings.TrimSuffix(pos[0], "/"), pos[1]
		var changed bool
		err := Tx(r.Vol, dbPath, true, func(db *sqlite3.Conn) (err error) {
			changed, err = set(db, ch, now)
			return err
		})
		if err != nil {
			return err
		}
		if !changed {
			fmt.Fprintln(r.Out, "progress: no change")
			return nil
		}
		fmt.Fprintf(r.Out, "progress: %s / %s updated\n", ch.driver, ch.capability)
		return r.writeMD()
	case "ls":
		driver := ""
		if len(args) > 1 {
			driver = strings.TrimSuffix(args[1], "/")
		}
		return Tx(r.Vol, dbPath, false, func(db *sqlite3.Conn) error {
			rows, err := list(db, driver)
			if err != nil {
				return err
			}
			for _, c := range rows {
				fmt.Fprintf(r.Out, "%-26s %-34s started %-16s parallels %-16s native %-16s %s\n", c.Driver, c.Capability, dash(c.Started), dash(c.Parallels), dash(c.Native), firstSentence(c.Notes))
			}
			return nil
		})
	case "platforms":
		var rows []PlatformCap
		err := Tx(r.Vol, dbPath, true, func(db *sqlite3.Conn) (err error) {
			rows, err = platformList(db)
			return err
		})
		if err != nil {
			return err
		}
		for _, c := range rows {
			fmt.Fprintf(r.Out, "%-13s %-42s mac %-8s linux %-8s win %-8s godeep %-8s seen %-10s %s\n",
				c.Area, c.Capability, c.MacOS, c.Linux, c.Win11, c.GoDeep, dash(c.Native), firstSentence(c.Notes))
		}
		areas, all := platformCounts(rows)
		fmt.Fprintln(r.Out)
		for _, c := range append(areas, all) {
			fmt.Fprintf(r.Out, "%-13s %s %3d of %3d seen on the Mac, %3d only in the code, %3d partial\n", c.Area, c.bar(), c.Seen, c.Total, c.Unseen, c.Partial)
		}
		return r.writeMD()
	case "platform":
		if len(args) < 3 || args[1] != "set" {
			return errors.New("usage: godev progress platform set CAPABILITY [--godeep yes|partial|no] [--native YYYY-MM-DD|none] [--notes TEXT]")
		}
		capability := args[2]
		var godeep, notes, native string
		for i := 3; i < len(args); i++ {
			a := args[i]
			if !strings.HasPrefix(a, "--") {
				return fmt.Errorf("unknown argument %s", a)
			}
			name, val, ok := strings.Cut(strings.TrimPrefix(a, "--"), "=")
			if !ok {
				if i+1 >= len(args) {
					return fmt.Errorf("%s needs a value", a)
				}
				i++
				val = args[i]
			}
			switch name {
			case "godeep":
				godeep = val
			case "native":
				native = strings.TrimSpace(val)
			case "notes":
				notes = strings.TrimSpace(val)
			default:
				return fmt.Errorf("unknown flag --%s", name)
			}
		}
		if err := Tx(r.Vol, dbPath, true, func(db *sqlite3.Conn) error {
			return platformSet(db, capability, godeep, notes, native)
		}); err != nil {
			return err
		}
		fmt.Fprintf(r.Out, "progress: platform %s updated\n", capability)
		return r.writeMD()
	case "md":
		if len(args) > 1 && args[1] == "--check" {
			doc, err := loadDocument(r.Vol, dbPath, false)
			if err != nil {
				return err
			}
			cur, _ := fs.ReadFile(r.Vol, mdPath)
			if string(cur) != doc {
				return fmt.Errorf("%s doesn't match %s: run `godev progress md` (never edit it by hand)", MD, DB)
			}
			return nil
		}
		return r.writeMD()
	case "message", "commit":
		var trailers []string
		dry := args[0] == "message"
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "--dry-run":
				dry = true
			case "--trailer":
				if i+1 >= len(args) {
					return errors.New("--trailer needs a value")
				}
				i++
				trailers = append(trailers, args[i])
			default:
				return fmt.Errorf("unknown argument %s", args[i])
			}
		}
		return r.commit(trailers, dry)
	}
	return fmt.Errorf("unknown progress command %q (%s)", args[0], usage)
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// commit makes the commit message from the pending events, marks
// them committed, regenerates docs/Progress.md, stages both progress files
// and commits whatever is staged. A failed commit puts the events back.
//
// Events that a plain git commit took are still marked pending in the
// database it committed, and merges carry them to everyone. They are marked
// here too, but the message is only about events that aren't in git yet.
func (r *Repo) commit(trailers []string, dry bool) error {
	dbPath := path.Join(r.Dir, DB)
	inGit, err := eventsInGit(r.Git)
	if err != nil {
		return err
	}
	var msg string
	var ids []int64
	read := func(db *sqlite3.Conn) error {
		waiting, err := pending(db)
		if err != nil {
			return err
		}
		var events []Event
		for _, e := range waiting {
			ids = append(ids, e.ID)
			if !inGit[e.key()] {
				events = append(events, e)
			}
		}
		if len(events) == 0 {
			return errors.New("nothing pending: update the table first (godev progress set DRIVER CAPABILITY ...)")
		}
		rows := map[[2]string]Capability{}
		for _, e := range events {
			k := [2]string{e.Driver, e.Capability}
			if _, ok := rows[k]; !ok {
				c, _, err := get(db, e.Driver, e.Capability)
				if err != nil {
					return err
				}
				rows[k] = c
			}
		}
		msg = message(events, rows, trailers)
		return nil
	}
	if err := Tx(r.Vol, dbPath, false, read); err != nil {
		return err
	}
	if dry {
		fmt.Fprint(r.Out, msg)
		return nil
	}
	stamp := r.Now().UTC().Format(time.RFC3339Nano)
	mark := func(value any) error {
		return Tx(r.Vol, dbPath, true, func(db *sqlite3.Conn) error {
			st, _, err := db.Prepare(`UPDATE events SET committed = ? WHERE id = ?`)
			if err != nil {
				return err
			}
			defer st.Close()
			for _, id := range ids {
				if s, ok := value.(string); ok {
					st.BindText(1, s)
				} else {
					st.BindNull(1)
				}
				st.BindInt64(2, id)
				if err := st.Exec(); err != nil {
					return err
				}
				st.Reset()
			}
			return nil
		})
	}
	if err := mark(stamp); err != nil {
		return err
	}
	undo := func(err error) error {
		if e := mark(nil); e != nil {
			return fmt.Errorf("%w (and putting the events back: %v)", err, e)
		}
		r.writeMD()
		return err
	}
	if err := r.writeMD(); err != nil {
		return undo(err)
	}
	if err := r.Git.Add(DB, MD); err != nil {
		return undo(err)
	}
	if err := r.Git.Commit(msg); err != nil {
		undo(err)
		r.Git.Add(DB, MD) // stage the put-back state
		return fmt.Errorf("progress: git commit failed; the changes are pending again: %w", err)
	}
	return nil
}
