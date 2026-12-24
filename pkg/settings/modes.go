package settings

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/ncruces/go-sqlite3"

	"godeep/pkg/web/mode"
)

// modesSchema is the browser's modes (pkg/web/mode), appended as a migration.
//
//	browser_modes     a mode, and the one that it takes the rest from
//	browser_keys      a value: whether the browser follows it, and the file of
//	                  Chromium's source that says it
//	browser_values    a mode's own values; key can end in @windows, @macos, @linux
//	browser_measured  where Gomium in its default mode and Chromium differed when both
//	                  loaded the same pages (tools/modecheck)
//
// Rows with own = 0 are the build's, and each build writes its own again
// (BrowserModes). Rows with own = 1 are the user's: they stay, and win.
//
//	SELECT * FROM browser_mode_values WHERE mode = 'chromium162' AND platform = 'macos'
//	SELECT * FROM browser_mode_diff WHERE a = 'chromium162' AND b = 'native' AND platform = 'macos'
//	SELECT * FROM browser_gaps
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

// ModePackage is the namespace of the mode that was chosen, under "mode", and
// of which build's rows are in the tables, under "rows".
const ModePackage = "godeep/pkg/web/mode"

// BrowserModes is the table of the browser's modes: the build's, with the
// user's own rows of godeep.db. It first writes the build's to godeep.db if
// others are there. When it fails, the table is the build's.
func (s *Store) BrowserModes(ctx context.Context) (*mode.Table, error) {
	t := mode.Builtin()
	if s == nil {
		return t, nil
	}
	sum := sha256.Sum256([]byte(modesSchema + mode.Text() + mode.Measured()))
	here := hex.EncodeToString(sum[:])
	kept, _, err := ForPackage[string](s, ModePackage).Get(ctx, "rows")
	if err != nil {
		return t, err
	}
	old := false // whether the user's rows still have a mode's old name
	if err := s.read(ctx, func(db *sqlite3.Conn) error {
		rows, err := texts(db, `SELECT 1 FROM browser_modes WHERE own = 1 AND parent = 'chromium' UNION ALL SELECT 1 FROM browser_values WHERE own = 1 AND mode = 'chromium'`)
		old = len(rows) > 0
		return err
	}); err != nil {
		return t, err
	}
	if kept != here || old {
		if err := s.tx(ctx, true, writeModes); err != nil {
			return t, err
		}
		if err := ForPackage[string](s, ModePackage).Put(ctx, "rows", here); err != nil {
			return t, err
		}
	}
	mine := t.Clone()
	err = s.read(ctx, func(db *sqlite3.Conn) error {
		// A mode can be the parent of one that is before it by name.
		rows, err := texts(db, `SELECT name, parent, about FROM browser_modes WHERE own = 1`)
		if err != nil {
			return err
		}
		for len(rows) > 0 {
			var left [][]string
			var bad error
			for _, r := range rows {
				if err := mine.AddMode(mode.Info{Name: r[0], Parent: r[1], About: r[2]}); err != nil {
					left, bad = append(left, r), err
				}
			}
			if len(left) == len(rows) {
				return bad
			}
			rows = left
		}
		rows, err = texts(db, `SELECT mode, key, value FROM browser_values WHERE own = 1`)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if err := mine.Set(r[0], r[1], r[2]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return t, fmt.Errorf("the browser's modes in %s: %w", s.Path(), err)
	}
	return mine, nil
}

// writeModes writes the build's rows over those of another build.
func writeModes(db *sqlite3.Conn) error {
	if err := db.Exec(`DELETE FROM browser_modes WHERE own = 0; DELETE FROM browser_values WHERE own = 0; DELETE FROM browser_keys; DELETE FROM browser_measured`); err != nil {
		return err
	}
	now := mode.Renamed("chromium")
	if err := insertTexts(db, `UPDATE browser_modes SET parent = ? WHERE own = 1 AND parent = 'chromium'`, now); err != nil {
		return err
	}
	if err := insertTexts(db, `UPDATE OR IGNORE browser_values SET mode = ? WHERE own = 1 AND mode = 'chromium'`, now); err != nil {
		return err
	}
	if err := db.Exec(`DELETE FROM browser_values WHERE own = 1 AND mode = 'chromium'`); err != nil {
		return err
	}
	t := mode.Builtin()
	for _, m := range t.Modes {
		// The build's mode takes the place of a user's of the same name.
		if err := insertTexts(db, `INSERT OR REPLACE INTO browser_modes (name, parent, about, own) VALUES (?, ?, ?, 0)`, m.Name, m.Parent, m.About); err != nil {
			return err
		}
		for k, v := range t.Values[m.Name] {
			if err := insertTexts(db, `INSERT INTO browser_values (mode, key, value, own) VALUES (?, ?, ?, 0)`, m.Name, k, v); err != nil {
				return err
			}
		}
	}
	for i, k := range t.Keys {
		area, _, _ := strings.Cut(k.Name, ".")
		if err := insertTexts(db, `INSERT INTO browser_keys (key, pos, area, follows, source, note) VALUES (?, ?, ?, ?, ?, ?)`, k.Name, fmt.Sprint(i), area, k.Follows, k.Source, k.Note); err != nil {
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
// (Chromium's if none was). Whatever goes wrong, there is a mode to use.
func (s *Store) BrowserMode(ctx context.Context, name string) (*mode.Mode, error) {
	t, err := s.BrowserModes(ctx)
	if name == "" {
		name = mode.Default
		if s != nil {
			if n, ok, _ := ForPackage[string](s, ModePackage).Get(ctx, "mode"); ok {
				name = mode.Renamed(n)
			}
		}
	}
	m, merr := t.Mode(name, mode.Platform())
	if merr != nil {
		return mode.Chromium(), merr
	}
	return m, err
}

// ChooseBrowserMode has the browser start in the mode called name from now on.
func (s *Store) ChooseBrowserMode(ctx context.Context, name string) error {
	t, err := s.BrowserModes(ctx)
	if err != nil {
		return err
	}
	if _, err := t.Mode(name, mode.Platform()); err != nil {
		return err
	}
	return ForPackage[string](s, ModePackage).Put(ctx, "mode", name)
}
