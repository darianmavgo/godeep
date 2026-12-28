package settings

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/ncruces/go-sqlite3"

	"github.com/darianmavgo/gomium/web/mode"
)

// modesSchema is the first form of browserSettingsSchema. Of its tables only
// browser_measured is used: where Gomium in a mode and the browser it is named
// after differed when both loaded the same pages (tools/modecheck).
const modesSchema = `
CREATE TABLE IF NOT EXISTS browser_modes (
	name   TEXT PRIMARY KEY,
	parent TEXT NOT NULL DEFAULT 'chromium',
	about  TEXT NOT NULL DEFAULT '',
	own    INTEGER NOT NULL DEFAULT 1
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS browser_keys (
	key     TEXT PRIMARY KEY,
	pos     INTEGER NOT NULL,
	area    TEXT NOT NULL,
	follows TEXT NOT NULL,
	source  TEXT NOT NULL,
	note    TEXT NOT NULL
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS browser_values (
	mode  TEXT NOT NULL,
	key   TEXT NOT NULL,
	own   INTEGER NOT NULL DEFAULT 1,
	value TEXT NOT NULL,
	PRIMARY KEY (mode, key, own)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS browser_measured (
	pos       INTEGER PRIMARY KEY,
	what      TEXT NOT NULL,
	chrome    TEXT NOT NULL,
	gomium    TEXT NOT NULL,
	seen_in   TEXT NOT NULL,
	reference TEXT NOT NULL
);
DROP VIEW IF EXISTS browser_mode_values;
CREATE VIEW browser_mode_values AS
	WITH RECURSIVE line(mode, ancestor, far) AS (
		SELECT name, name, 0 FROM browser_modes
		UNION ALL
		SELECT line.mode, m.parent, far + 1 FROM line JOIN browser_modes m ON m.name = line.ancestor WHERE m.parent <> '' AND far < 20
	), platforms(platform) AS (VALUES ('windows'), ('macos'), ('linux'))
	SELECT mode, platform, key, area, value, set_by, own, follows, source, note FROM (
		SELECT line.mode, p.platform, k.key, k.area, v.value, v.mode AS set_by, v.own, k.follows, k.source, k.note,
			row_number() OVER (PARTITION BY line.mode, p.platform, k.key ORDER BY line.far, instr(v.key, '@') = 0, v.own DESC) AS nth
		FROM line CROSS JOIN platforms p CROSS JOIN browser_keys k
		JOIN browser_values v ON v.mode = line.ancestor AND v.key IN (k.key, k.key || '@' || p.platform)
		WHERE NOT (k.follows = 'fixed' AND v.own = 1)
	) WHERE nth = 1;
DROP VIEW IF EXISTS browser_mode_diff;
CREATE VIEW browser_mode_diff AS
	SELECT a.mode AS a, b.mode AS b, a.platform, a.key, a.value AS a_value, b.value AS b_value, a.follows, a.source, a.note
	FROM browser_mode_values a JOIN browser_mode_values b ON b.key = a.key AND b.platform = a.platform AND b.value <> a.value;
DROP VIEW IF EXISTS browser_gaps;
CREATE VIEW browser_gaps AS
	SELECT 'table' AS found_by, key AS what, follows, note AS chromium, '' AS gomium FROM browser_keys WHERE follows <> 'yes'
	UNION ALL
	SELECT 'measured', what, 'no', chrome, gomium FROM browser_measured;
`

// browserSettingsSchema is the browser's settings in each of its modes: one
// row for each, with nothing to work out from others. It replaces modesSchema,
// whose tables stay, as tables never go, but have nothing any more; only
// browser_measured is still used.
//
// To change a setting, change its value: the next window runs with it. Where
// value isn't default_value it is the user's, and a new build leaves it. A new
// mode is a row with its name; the settings it lacks are added from
// chromium162's.
//
//	UPDATE browser_settings SET value = '3' WHERE mode = 'chromium162' AND setting = 'connection.per_host'
//	SELECT * FROM browser_settings_compared WHERE same = 'no'
const browserSettingsSchema = `
DROP VIEW IF EXISTS browser_mode_values;
DROP VIEW IF EXISTS browser_mode_diff;
DROP VIEW IF EXISTS browser_gaps;
CREATE TABLE IF NOT EXISTS browser_settings (
	mode          TEXT NOT NULL,
	area          TEXT NOT NULL DEFAULT '',
	setting       TEXT NOT NULL,
	platform      TEXT NOT NULL DEFAULT 'any',
	value         TEXT NOT NULL,
	default_value TEXT NOT NULL DEFAULT '',
	used          TEXT NOT NULL DEFAULT '',
	chromium_name TEXT NOT NULL DEFAULT '',
	source        TEXT NOT NULL DEFAULT '',
	note          TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (mode, setting, platform)
) WITHOUT ROWID;
DROP VIEW IF EXISTS browser_settings_compared;
CREATE VIEW browser_settings_compared AS
	WITH platforms(platform) AS (VALUES ('windows'), ('macos'), ('linux')),
	each AS (
		SELECT s.area, s.setting, p.platform, s.mode, s.value, s.used, s.chromium_name, max(s.platform <> 'any') AS own
		FROM browser_settings s JOIN platforms p ON s.platform IN ('any', p.platform)
		GROUP BY s.mode, s.setting, p.platform
	),
	side AS (
		SELECT area, setting, platform, used, chromium_name,
			max(CASE mode WHEN 'chromium162' THEN value END) AS chromium162,
			max(CASE mode WHEN 'googlechrome159' THEN value END) AS googlechrome159,
			max(CASE mode WHEN 'native' THEN value END) AS native,
			max(CASE mode WHEN 'dev' THEN value END) AS dev
		FROM each GROUP BY setting, platform
	)
	SELECT area, setting, CASE count(*) WHEN 3 THEN 'any' ELSE group_concat(platform, ', ') END AS platform,
		chromium162, googlechrome159, native, dev,
		CASE WHEN chromium162 = googlechrome159 AND chromium162 = native AND chromium162 = dev THEN 'yes' ELSE 'no' END AS same,
		used, chromium_name
	FROM side GROUP BY setting, chromium162, googlechrome159, native, dev ORDER BY setting, platform;
`

// compareSchema was the first form of besideSchema. Its table is empty now.
const compareSchema = `
CREATE TABLE IF NOT EXISTS browser_gomium162 (
	setting  TEXT PRIMARY KEY,
	same     TEXT NOT NULL,
	gomium   TEXT NOT NULL,
	chromium TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;
`

// besideSchema is the view for people that puts the mode chromium162 beside
// gomium162, which is what Gomium does today: what isn't the same comes first,
// with what tools/modecheck measured on pages. A setting that Gomium uses only
// partly isn't the same, whatever its value, nor is what Gomium has for its own
// name.
//
//	SELECT * FROM chromium162_vs_gomium162
const besideSchema = `
DROP VIEW IF EXISTS chromium162_vs_gomium162;
CREATE VIEW chromium162_vs_gomium162 AS
	SELECT setting, platform, chromium162, gomium162, same, note FROM (
		SELECT c.setting, CASE c.platform WHEN 'any' THEN g.platform ELSE c.platform END AS platform, c.value AS chromium162, g.value AS gomium162,
			CASE WHEN c.value <> g.value OR c.used = 'partly' THEN 'no'
				WHEN c.used = 'fixed' AND c.setting NOT IN ('navigator.webdriver', 'own.platform') THEN 'no'
				ELSE 'yes' END AS same,
			c.used || CASE WHEN g.note = '' THEN '' ELSE ': ' || g.note END AS note,
			CASE c.area WHEN 'pref' THEN 3 WHEN 'site' THEN 2 ELSE 0 END AS part
		FROM browser_settings c JOIN browser_settings g
			ON g.mode = 'gomium162' AND g.setting = c.setting AND (g.platform = c.platform OR g.platform = 'any' OR c.platform = 'any')
		WHERE c.mode = 'chromium162'
		UNION ALL
		SELECT what, 'windows', CASE chrome WHEN '' THEN 'nothing' ELSE chrome END, CASE gomium WHEN '' THEN 'nothing' ELSE gomium END,
			'no', 'measured: ' || seen_in, 1
		FROM browser_measured WHERE reference LIKE 'Chromium 162.%'
	) ORDER BY same, chromium162 = gomium162, part, setting, platform;
`

// areasSchema has what each area of settings is about, in the table
// browser_areas and beside the settings of the view.
const areasSchema = `
CREATE TABLE IF NOT EXISTS browser_areas (
	area     TEXT PRIMARY KEY,
	meaning  TEXT NOT NULL,
	settings INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
DROP VIEW IF EXISTS chromium162_vs_gomium162;
CREATE VIEW chromium162_vs_gomium162 AS
	SELECT setting, platform, chromium162, gomium162, same, note, area_meaning FROM (
		SELECT c.setting, CASE c.platform WHEN 'any' THEN g.platform ELSE c.platform END AS platform, c.value AS chromium162, g.value AS gomium162,
			CASE WHEN c.value <> g.value OR c.used = 'partly' THEN 'no'
				WHEN c.used = 'fixed' AND c.setting NOT IN ('navigator.webdriver', 'gomium_identity.platform') THEN 'no'
				ELSE 'yes' END AS same,
			c.used || CASE WHEN g.note = '' THEN '' ELSE ': ' || g.note END AS note,
			CASE c.area WHEN 'preference' THEN 3 WHEN 'site_permission' THEN 2 ELSE 0 END AS part,
			coalesce((SELECT meaning FROM browser_areas a WHERE a.area = c.area), '') AS area_meaning
		FROM browser_settings c JOIN browser_settings g
			ON g.mode = 'gomium162' AND g.setting = c.setting AND (g.platform = c.platform OR g.platform = 'any' OR c.platform = 'any')
		WHERE c.mode = 'chromium162'
		UNION ALL
		SELECT what, 'windows', CASE chrome WHEN '' THEN 'nothing' ELSE chrome END, CASE gomium WHEN '' THEN 'nothing' ELSE gomium END,
			'no', 'measured: ' || seen_in, 1, 'What tools/modecheck saw on test pages'
		FROM browser_measured WHERE reference LIKE 'Chromium 162.%'
	) ORDER BY same, chromium162 = gomium162, part, setting, platform;
`

// ModePackage is the namespace of the mode that was chosen, under "mode", and
// of which build's defaults are in browser_settings, under "defaults".
const ModePackage = "github.com/darianmavgo/gomium/web/mode"

// settingsSum tells the builds' settings apart.
var settingsSum = sync.OnceValue(func() string {
	sum := sha256.Sum256([]byte(browserSettingsSchema + areasSchema + mode.Text() + mode.Measured()))
	return hex.EncodeToString(sum[:])
})

// BrowserModes is what browser_settings says. It first brings the build's
// defaults there, if others are, and what else is missing. When it fails, the
// table is the build's.
func (s *Store) BrowserModes(ctx context.Context) (*mode.Table, error) {
	t := mode.Builtin()
	if s == nil {
		return t, nil
	}
	kept, _, err := ForPackage[string](s, ModePackage).Get(ctx, "defaults")
	if err != nil {
		return t, err
	}
	whole := false
	if kept == settingsSum() {
		if err := s.read(ctx, func(db *sqlite3.Conn) (err error) {
			whole, err = settingsWhole(db)
			return err
		}); err != nil {
			return t, err
		}
	}
	if !whole {
		if err := s.tx(ctx, true, writeBrowserSettings); err != nil {
			return t, err
		}
		if err := ForPackage[string](s, ModePackage).Put(ctx, "defaults", settingsSum()); err != nil {
			return t, err
		}
	}
	var rows [][]string
	if err := s.read(ctx, func(db *sqlite3.Conn) (err error) {
		rows, err = texts(db, `SELECT mode, setting, platform, value FROM browser_settings`)
		return err
	}); err != nil {
		return t, err
	}
	have := &mode.Table{Keys: t.Keys, Values: map[string]map[string]string{}}
	for _, m := range t.Modes {
		have.Modes = append(have.Modes, mode.Info{Name: m.Name, About: m.About})
	}
	for _, r := range rows {
		if have.Values[r[0]] == nil {
			have.Values[r[0]] = map[string]string{}
			if !slices.ContainsFunc(t.Modes, func(m mode.Info) bool { return m.Name == r[0] }) {
				have.Modes = append(have.Modes, mode.Info{Name: r[0], About: "one's own"})
			}
		}
		if r[2] != "any" {
			r[1] += "@" + r[2]
		}
		have.Values[r[0]][r[1]] = r[3]
	}
	return have, nil
}

// SetBrowserSetting changes a setting of a mode on every platform. The next
// BrowserModes has it, and a new build leaves it.
func (s *Store) SetBrowserSetting(ctx context.Context, name, setting, value string) error {
	if _, err := s.BrowserModes(ctx); err != nil { // the rows have to be there
		return err
	}
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		err := insertTexts(db, `UPDATE browser_settings SET value = ? WHERE mode = ? AND setting = ? AND used <> 'fixed'`, value, name, setting)
		if err == nil && db.Changes() == 0 {
			err = fmt.Errorf("%s: there is no setting %s to change", name, setting)
		}
		return err
	})
}

// settingsWhole reports whether every mode has every setting, and what is
// fixed is as it was.
func settingsWhole(db *sqlite3.Conn) (bool, error) {
	rows, err := texts(db, `SELECT count(DISTINCT setting) FROM browser_settings GROUP BY mode
		UNION ALL SELECT -1 FROM browser_settings WHERE used = '' OR used = 'fixed' AND value <> default_value`)
	if err != nil {
		return false, err
	}
	want := fmt.Sprint(len(mode.Builtin().Keys))
	return len(rows) >= len(mode.Builtin().Modes) && !slices.ContainsFunc(rows, func(r []string) bool { return r[0] != want }), nil
}

// writeBrowserSettings brings the build's defaults to browser_settings. Values
// that aren't the default stay.
func writeBrowserSettings(db *sqlite3.Conn) error {
	old, err := texts(db, `SELECT mode, setting, platform, value, default_value FROM browser_settings`)
	if err != nil {
		return err
	}
	type at struct{ mode, setting, platform string }
	mine := map[at]string{} // what the user changed
	names := map[string]bool{}
	for _, m := range mode.Builtin().Modes {
		names[m.Name] = true
	}
	var own []string // the user's modes
	for _, r := range old {
		r[1] = mode.RenamedSetting(r[1])
		if !names[r[0]] {
			names[r[0]] = true
			own = append(own, r[0])
		}
		if r[3] != r[4] {
			mine[at{r[0], r[1], r[2]}] = r[3]
		}
	}
	if len(old) == 0 { // rows of the tables before
		was, err := texts(db, `SELECT mode, key, value FROM browser_values WHERE own = 1`)
		if err != nil {
			return err
		}
		for _, r := range was {
			m := mode.Renamed(r[0])
			if !names[m] {
				names[m] = true
				own = append(own, m)
			}
			key, platform, on := strings.Cut(r[1], "@")
			key = mode.RenamedSetting(key)
			if !on {
				platform = "any"
			}
			mine[at{m, key, platform}] = r[2]
		}
	}
	rows, err := mode.Builtin().Rows()
	if err != nil {
		return err
	}
	for _, m := range own {
		for _, r := range rows {
			if r.Mode == mode.Default {
				r.Mode = m
				rows = append(rows, r)
			}
		}
	}
	if err := db.Exec(`DELETE FROM browser_settings; DELETE FROM browser_measured; DELETE FROM browser_gomium162; DELETE FROM browser_areas;
		DELETE FROM browser_modes WHERE own = 0; DELETE FROM browser_values WHERE own = 0; DELETE FROM browser_keys`); err != nil {
		return err
	}
	insert := func(r mode.Row, value string) error {
		area, _, _ := strings.Cut(r.Name, ".")
		return insertTexts(db, `INSERT INTO browser_settings (mode, area, setting, platform, value, default_value, used, chromium_name, source, note) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.Mode, area, r.Name, r.Platform, value, r.Value, r.Used, r.Chromium, r.Source, r.Note)
	}
	for _, r := range rows {
		value := r.Value
		if !r.Fixed() {
			if v, ok := mine[at{r.Mode, r.Name, "any"}]; ok {
				value = v
			}
			if v, ok := mine[at{r.Mode, r.Name, r.Platform}]; ok {
				value = v
			}
		}
		if err := insert(r, value); err != nil {
			return err
		}
		if r.Platform != "any" || r.Fixed() {
			continue
		}
		for _, p := range []string{"windows", "macos", "linux"} { // the user's own rows for one of them
			if v, ok := mine[at{r.Mode, r.Name, p}]; ok {
				r.Platform = p
				if err := insert(r, v); err != nil {
					return err
				}
			}
		}
	}
	for _, a := range mode.Builtin().Areas {
		if err := insertTexts(db, `INSERT INTO browser_areas (area, meaning, settings) SELECT ?1, ?2, count(DISTINCT setting) FROM browser_settings WHERE area = ?1`, a.Name, a.Meaning); err != nil {
			return err
		}
	}
	for _, d := range mode.Differences() {
		if err := insertTexts(db, `INSERT INTO browser_measured (what, chrome, gomium, seen_in, reference) VALUES (?, ?, ?, ?, ?)`, d.What, d.Chrome, d.Gomium, d.SeenIn, d.Reference); err != nil {
			return err
		}
	}
	return nil
}

// insertTexts runs a statement with args as its texts.
func insertTexts(db *sqlite3.Conn, sql string, args ...string) error {
	st, _, err := db.Prepare(sql)
	if err != nil {
		return err
	}
	defer st.Close()
	for i, a := range args {
		if err := st.BindText(i+1, a); err != nil {
			return err
		}
	}
	return st.Exec()
}

func texts(db *sqlite3.Conn, sql string) (out [][]string, err error) {
	st, _, err := db.Prepare(sql)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	for st.Step() {
		row := make([]string, st.ColumnCount())
		for i := range row {
			row[i] = strings.Clone(st.ColumnText(i))
		}
		out = append(out, row)
	}
	return out, st.Err()
}

// BrowserMode is the mode called name, or with "" the one that was chosen
// (chromium162 if none was). Whatever goes wrong, there is a mode to use.
func (s *Store) BrowserMode(ctx context.Context, name string) (*mode.Mode, error) {
	t, err := s.BrowserModes(ctx)
	if name == "" {
		name = cmp.Or(s.ChosenBrowserMode(ctx), mode.Default)
	} else {
		name = mode.Renamed(strings.ToLower(name))
	}
	m, merr := t.Mode(name, mode.Platform())
	if merr != nil {
		if name == mode.Today { // the table has it in pieces: as it is built in
			if b, berr := mode.Builtin().Mode(name, mode.Platform()); berr == nil {
				return b, merr
			}
		}
		return mode.Chromium(), merr
	}
	return m, err
}

// ChosenBrowserMode is what ChooseBrowserMode kept, or "".
func (s *Store) ChosenBrowserMode(ctx context.Context) string {
	if s == nil {
		return ""
	}
	n, _, _ := ForPackage[string](s, ModePackage).Get(ctx, "mode")
	return mode.Renamed(n)
}

// ChooseBrowserMode keeps the mode called name as the user's choice for future
// launches.
func (s *Store) ChooseBrowserMode(ctx context.Context, name string) error {
	name = mode.Renamed(strings.ToLower(name))
	t, err := s.BrowserModes(ctx)
	if err != nil {
		return err
	}
	if _, err := t.Mode(name, mode.Platform()); err != nil {
		return err
	}
	return ForPackage[string](s, ModePackage).Put(ctx, "mode", name)
}
