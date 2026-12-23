package sqlmerge

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/ncruces/go-sqlite3/driver"
)

const schema = `
CREATE TABLE caps (driver TEXT, cap TEXT, notes TEXT, native TEXT, PRIMARY KEY (driver, cap)) WITHOUT ROWID;
CREATE TABLE events (id INTEGER PRIMARY KEY, value TEXT);
CREATE TABLE plain (v TEXT);
CREATE VIEW v AS SELECT cap FROM caps;
INSERT INTO caps VALUES ('a', '1', 'n', ''), ('b', '1', 'n', ''), ('c', '1', 'n', '');
INSERT INTO events (value) VALUES ('first');
INSERT INTO plain VALUES ('p'), ('q');`

// edited is the database after the statements, from a file.
func edited(t *testing.T, stmts ...string) []byte {
	t.Helper()
	file := filepath.Join(t.TempDir(), "t.db")
	db, err := sql.Open("sqlite3", file)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range append([]string{"PRAGMA journal_mode=WAL", schema}, stmts...) {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func query(t *testing.T, b []byte, q string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "q.db")
	if err := os.WriteFile(file, b, 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var s sql.NullString
	if err := db.QueryRow(q).Scan(&s); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return s.String
}

func TestMerge(t *testing.T) {
	ctx := context.Background()
	base := edited(t)
	ours := edited(t, `UPDATE caps SET notes = 'ours' WHERE driver = 'a'`, `INSERT INTO caps VALUES ('d', '1', 'o', '')`,
		`INSERT INTO events (value) VALUES ('ours')`, `DELETE FROM plain WHERE v = 'p'`)
	theirs := edited(t, `UPDATE caps SET native = 'yes', notes = 'theirs' WHERE driver IN ('a', 'b')`, `DELETE FROM caps WHERE driver = 'c'`,
		`INSERT INTO caps VALUES ('e', '1', 't', NULL)`, `INSERT INTO events (value) VALUES ('theirs')`,
		`CREATE TABLE extra (x INTEGER PRIMARY KEY, y BLOB)`, `INSERT INTO extra VALUES (7, x'00ff')`, `CREATE INDEX i ON extra (y)`,
		`DROP VIEW v`, `CREATE VIEW v AS SELECT driver FROM caps`)
	got, notes, err := Merge(ctx, base, ours, theirs)
	if err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]string{
		`SELECT group_concat(driver || ':' || notes || ':' || ifnull(native, 'NULL'), ' ') FROM (SELECT * FROM caps ORDER BY driver)`: "a:theirs:yes b:theirs:yes d:o: e:t:NULL",
		`SELECT group_concat(id || value, ' ') FROM (SELECT * FROM events ORDER BY id)`:                                               "1first 2ours 3theirs",
		`SELECT group_concat(v, ' ') FROM plain`:   "q",
		`SELECT x || hex(y) FROM extra`:            "700FF",
		`SELECT count(*) FROM v WHERE driver > ''`: "4",
		`PRAGMA integrity_check`:                   "ok",
		`PRAGMA journal_mode`:                      "wal",
	} {
		if s := query(t, got, q); s != want {
			t.Errorf("%s: %q, want %q", q, s, want)
		}
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "notes changed on both sides") {
		t.Errorf("notes: %q", notes)
	}
}

func TestMergeRefuses(t *testing.T) {
	base := edited(t)
	for _, c := range [][3]string{
		{"a row added twice", `INSERT INTO caps VALUES ('x', '1', 'o', '')`, `INSERT INTO caps VALUES ('x', '1', 't', '')`},
		{"new column", `UPDATE caps SET notes = 'x'`, `ALTER TABLE plain ADD COLUMN w TEXT`},
		{"dropped table", `UPDATE caps SET notes = 'x'`, `DROP TABLE plain`},
	} {
		if _, _, err := Merge(context.Background(), base, edited(t, c[1]), edited(t, c[2])); err == nil {
			t.Errorf("%s: merged", c[0])
		} else {
			t.Log(fmt.Sprint(c[0], ": ", err))
		}
	}
	if _, _, err := Merge(context.Background(), base, []byte("SQLite format 3\x00"), []byte("text")); err == nil {
		t.Error("merged what is no database")
	}
}

// Events are told by what they say: merges both ways, then again, give each
// one once, whatever its id is where.
func TestMergeEvents(t *testing.T) {
	ctx := context.Background()
	const table = `DROP TABLE events; CREATE TABLE events (id INTEGER PRIMARY KEY, value TEXT, committed TEXT);
		INSERT INTO events (value, committed) VALUES ('old', 'x'), ('gone', NULL), ('pending', NULL);`
	const list = `SELECT group_concat(value || ':' || ifnull(committed, '-'), ' ') FROM (SELECT * FROM events ORDER BY id)`
	merge := func(base, ours, theirs []byte) []byte {
		t.Helper()
		m, notes, err := Merge(ctx, base, ours, theirs)
		if err != nil || len(notes) > 0 {
			t.Fatal(err, notes)
		}
		return m
	}
	base := edited(t, table)
	a := edited(t, table, `INSERT INTO events (value) VALUES ('a')`, `DELETE FROM events WHERE value = 'gone'`)
	b := edited(t, table, `INSERT INTO events (value) VALUES ('b1'), ('b2')`, `UPDATE events SET committed = 'y' WHERE value = 'pending'`)

	ab, ba := merge(base, a, b), merge(base, b, a)
	if got := query(t, ab, list); got != "old:x pending:y a:- b1:- b2:-" {
		t.Errorf("a with b: %s", got)
	}
	if got := query(t, ba, list); got != "old:x pending:y b1:- b2:- a:-" {
		t.Errorf("b with a: %s", got)
	}
	// Each side has now merged the other: the ids differ, the events don't.
	for _, base := range [][]byte{base, a, b} {
		if got := query(t, merge(base, ab, ba), list); got != "old:x pending:y a:- b1:- b2:-" {
			t.Errorf("merged again: %s", got)
		}
	}
	// Duplicates from before go.
	twice := edited(t, table, `INSERT INTO events (value, committed) VALUES ('pending', 'z'), ('old', 'x')`)
	if got := query(t, merge(base, twice, a), list); got != "old:x pending:z a:-" {
		t.Errorf("with duplicates: %s", got)
	}
}
