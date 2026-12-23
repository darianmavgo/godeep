// Package sqlmerge merges two edited versions of a SQLite database with the
// version both started from, row by row, as tools/sqlite-merge.sh does with
// sqldiff: what changed from base to theirs is applied to ours. It needs no
// files and no other program.
package sqlmerge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/ext/serdes"
)

// Is reports whether b is a SQLite database.
func Is(b []byte) bool { return bytes.HasPrefix(b, []byte("SQLite format 3\x00")) }

// Merge returns ours with the changes from base to theirs. Where both sides
// changed one value, theirs is kept and named in notes. An error means that
// the sides don't fit together (one row added twice with different contents,
// a table's columns changed), and there is no result.
func Merge(ctx context.Context, base, ours, theirs []byte) (merged []byte, notes []string, err error) {
	if bytes.Equal(base, theirs) || bytes.Equal(ours, theirs) {
		return ours, nil, nil
	}
	if bytes.Equal(base, ours) {
		return theirs, nil, nil
	}
	var dbs [3]*memDB
	for i, b := range [][]byte{base, ours, theirs} {
		if dbs[i], err = open(ctx, b); err != nil {
			return nil, nil, err
		}
		defer dbs[i].close()
	}
	b, o, t := dbs[0], dbs[1], dbs[2]
	if err := o.exec("BEGIN"); err != nil {
		return nil, nil, err
	}
	if err := mergeSchema(b, o, t); err != nil {
		return nil, nil, err
	}
	for _, name := range t.tables {
		n, err := mergeTable(name, b, o, t)
		if err != nil {
			return nil, nil, fmt.Errorf("table %s: %w", name, err)
		}
		notes = append(notes, n...)
	}
	if err := o.exec("COMMIT"); err != nil {
		return nil, nil, err
	}
	check, err := o.query("PRAGMA integrity_check")
	if err != nil {
		return nil, nil, err
	}
	if len(check) != 1 || check[0][0] != "ok" {
		return nil, nil, fmt.Errorf("integrity_check: %v", check)
	}
	if merged, err = o.bytes(); err != nil {
		return nil, nil, err
	}
	copy(merged[18:20], ours[18:20]) // the journal mode open changed
	return merged, notes, nil
}

type memDB struct {
	c      *sqlite3.Conn
	schema map[string]object // by type and name
	order  []string          // schema's keys, as they were created
	tables []string
}

type object struct{ kind, name, sql string }

// open loads a database file's bytes into memory.
func open(ctx context.Context, b []byte) (*memDB, error) {
	if !Is(b) || len(b) < 100 {
		return nil, errors.New("not a SQLite database")
	}
	b = bytes.Clone(b)
	b[18], b[19] = 1, 1 // a database in memory can't use a write-ahead log
	c, err := sqlite3.Open(":memory:")
	if err != nil {
		return nil, err
	}
	c.SetInterrupt(ctx)
	m := &memDB{c: c, schema: map[string]object{}}
	if err := m.load(b); err != nil {
		m.close()
		return nil, err
	}
	return m, nil
}

// serdes hands the bytes over in one place for the whole program.
var serdesMu sync.Mutex

func (m *memDB) load(b []byte) error {
	serdesMu.Lock()
	err := serdes.Deserialize(m.c, "main", b)
	serdesMu.Unlock()
	if err != nil {
		return err
	}
	rows, err := m.query("SELECT type, name, sql FROM sqlite_master WHERE sql IS NOT NULL AND name NOT LIKE 'sqlite\\_%' ESCAPE '\\' ORDER BY rowid")
	if err != nil {
		return err
	}
	for _, r := range rows {
		o := object{r[0].(string), r[1].(string), r[2].(string)}
		if o.kind == "table" {
			if strings.HasPrefix(strings.ToUpper(o.sql), "CREATE VIRTUAL") {
				return fmt.Errorf("virtual table %s: can't merge", o.name)
			}
			m.tables = append(m.tables, o.name)
		}
		key := o.kind + " " + o.name
		m.schema[key] = o
		m.order = append(m.order, key)
	}
	return nil
}

func (m *memDB) bytes() ([]byte, error) {
	serdesMu.Lock()
	defer serdesMu.Unlock()
	return serdes.Serialize(m.c, "main")
}

func (m *memDB) close() { m.c.Close() }

func (m *memDB) exec(q string, args ...any) error {
	_, err := m.query(q, args...)
	return err
}

// query runs one statement and returns its rows. Values are int64, float64,
// string, []byte or nil, exactly as stored.
func (m *memDB) query(q string, args ...any) (rows [][]any, err error) {
	s, _, err := m.c.Prepare(q)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	for i, a := range args {
		switch a := a.(type) {
		case nil:
			err = s.BindNull(i + 1)
		case int64:
			err = s.BindInt64(i+1, a)
		case float64:
			err = s.BindFloat(i+1, a)
		case string:
			err = s.BindText(i+1, a)
		case []byte:
			err = s.BindBlob(i+1, a)
		default:
			err = fmt.Errorf("a %T is no SQLite value", a)
		}
		if err != nil {
			return nil, err
		}
	}
	for s.Step() {
		row := make([]any, s.ColumnCount())
		for i := range row {
			switch s.ColumnType(i) {
			case sqlite3.INTEGER:
				row[i] = s.ColumnInt64(i)
			case sqlite3.FLOAT:
				row[i] = s.ColumnFloat(i)
			case sqlite3.TEXT:
				row[i] = s.ColumnText(i)
			case sqlite3.BLOB:
				row[i] = s.ColumnBlob(i, []byte{})
			}
		}
		rows = append(rows, row)
	}
	return rows, s.Err()
}

// mergeSchema gives ours the tables, indexes, views and triggers theirs
// added, and drops what theirs dropped.
func mergeSchema(b, o, t *memDB) error {
	for _, key := range b.order {
		if _, kept := t.schema[key]; kept {
			continue
		}
		was := b.schema[key]
		is, ok := o.schema[key]
		if !ok {
			continue
		}
		if was.kind == "table" || is.sql != was.sql {
			return fmt.Errorf("%s was dropped on one side", key)
		}
		if err := o.exec("DROP " + was.kind + " " + quote(was.name)); err != nil {
			return err
		}
	}
	for _, key := range t.order {
		new, is, was := t.schema[key], o.schema[key], b.schema[key]
		if new.sql == is.sql || new.sql == was.sql && is.sql != "" {
			continue
		}
		if new.sql == was.sql {
			return fmt.Errorf("%s was dropped on one side", key)
		}
		if is.sql != "" { // both have it, and theirs changed it
			if is.sql != was.sql || new.kind == "table" {
				return fmt.Errorf("%s: its definition changed", key)
			}
			if err := o.exec("DROP " + new.kind + " " + quote(new.name)); err != nil {
				return err
			}
		}
		if err := o.exec(new.sql); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	return nil
}

type table struct {
	cols []string // the key's columns first
	nkey int
	rows map[string][]any
	keys []string // rows' keys, in the table's order
}

// read reads a whole table; one that isn't there is empty.
func (m *memDB) read(name string) (*table, error) {
	t := &table{rows: map[string][]any{}}
	info, err := m.query("SELECT name, pk FROM pragma_table_info(?) ORDER BY pk = 0, pk, cid", name)
	if err != nil {
		return nil, err
	}
	for _, r := range info {
		if r[1].(int64) > 0 {
			t.nkey++
		}
		t.cols = append(t.cols, r[0].(string))
	}
	if len(t.cols) == 0 {
		return t, nil
	}
	if t.nkey == 0 {
		t.cols, t.nkey = append([]string{"rowid"}, t.cols...), 1
	}
	rows, err := m.query("SELECT " + t.list(t.cols, "%s", ", ") + " FROM " + quote(name) + " ORDER BY " + t.list(t.cols[:t.nkey], "%s", ", "))
	if err != nil {
		return nil, err
	}
	for _, vals := range rows {
		key := fmt.Sprintf("%#v", vals[:t.nkey])
		t.rows[key] = vals
		t.keys = append(t.keys, key)
	}
	return t, nil
}

func (t *table) list(cols []string, format, sep string) string {
	var s []string
	for _, c := range cols {
		s = append(s, fmt.Sprintf(format, quote(c)))
	}
	return strings.Join(s, sep)
}

func mergeTable(name string, b, o, t *memDB) (notes []string, err error) {
	bt, err := b.read(name)
	if err != nil {
		return nil, err
	}
	ot, err := o.read(name)
	if err != nil {
		return nil, err
	}
	tt, err := t.read(name)
	if err != nil {
		return nil, err
	}
	if len(bt.cols) > 0 && !reflect.DeepEqual(bt.cols, tt.cols) || !reflect.DeepEqual(ot.cols, tt.cols) {
		return nil, errors.New("its columns differ")
	}
	if name == "events" && tt.nkey == 1 && tt.cols[0] == "id" {
		return nil, mergeEvents(bt, ot, tt, o)
	}
	at := quote(name)
	where := " WHERE " + tt.list(tt.cols[:tt.nkey], "%s = ?", " AND ")
	for _, key := range bt.keys {
		if _, kept := tt.rows[key]; kept {
			continue
		}
		was, is := bt.rows[key], ot.rows[key]
		if is == nil {
			continue
		}
		if !reflect.DeepEqual(was, is) {
			notes = append(notes, fmt.Sprintf("%s %v: deleted on one side, changed on the other: deleted", name, is[:tt.nkey]))
		}
		if err := o.exec("DELETE FROM "+at+where, was[:tt.nkey]...); err != nil {
			return nil, err
		}
	}
	for _, key := range tt.keys {
		new, was, is := tt.rows[key], bt.rows[key], ot.rows[key]
		if was == nil {
			if is != nil {
				if reflect.DeepEqual(new, is) {
					continue
				}
				return nil, fmt.Errorf("%v was added on both sides", new[:tt.nkey])
			}
			q := "INSERT INTO " + at + " (" + tt.list(tt.cols, "%s", ", ") + ") VALUES (?" + strings.Repeat(", ?", len(tt.cols)-1) + ")"
			if err := o.exec(q, new...); err != nil {
				return nil, err
			}
			continue
		}
		var set []string
		var vals []any
		for i := tt.nkey; i < len(tt.cols); i++ {
			if reflect.DeepEqual(new[i], was[i]) {
				continue
			}
			set = append(set, tt.cols[i])
			vals = append(vals, new[i])
			if is != nil && !reflect.DeepEqual(is[i], was[i]) && !reflect.DeepEqual(is[i], new[i]) {
				notes = append(notes, fmt.Sprintf("%s %v: %s changed on both sides: theirs kept", name, new[:tt.nkey], tt.cols[i]))
			}
		}
		if len(set) == 0 {
			continue
		}
		if is == nil {
			notes = append(notes, fmt.Sprintf("%s %v: deleted on one side, changed on the other: deleted", name, new[:tt.nkey]))
			continue
		}
		q := "UPDATE " + at + " SET " + tt.list(set, "%s = ?", ", ") + where
		if err := o.exec(q, append(vals, new[:tt.nkey]...)...); err != nil {
			return nil, err
		}
	}
	return notes, nil
}

// mergeEvents merges the progress log. An event is told by what it says, not
// by its id: both sides number their new events alike, and one that came by
// way of an earlier merge has another id there. So the log takes every event
// once, duplicates that earlier merges made go, and an event that either side
// committed is committed.
func mergeEvents(b, o, t *table, db *memDB) error {
	committed := slices.Index(t.cols, "committed")
	says := func(row []any) string {
		row = slices.Clone(row)
		row[0] = nil
		if committed > 0 {
			row[committed] = nil
		}
		return fmt.Sprintf("%#v", row)
	}
	in := func(t *table) map[string][]any { // the first of each, committed if any is
		m := map[string][]any{}
		for _, key := range t.keys {
			row := t.rows[key]
			first, ok := m[says(row)]
			if !ok {
				m[says(row)] = slices.Clone(row)
			} else if committed > 0 && first[committed] == nil {
				first[committed] = row[committed]
			}
		}
		return m
	}
	was, is, new := in(b), in(o), in(t)
	for _, key := range o.keys {
		row := o.rows[key]
		s := says(row)
		keep := is[s]
		if was[s] != nil && new[s] == nil || keep[0] != row[0] {
			if err := db.exec("DELETE FROM events WHERE id = ?", row[0]); err != nil {
				return err
			}
			continue
		}
		if committed < 0 {
			continue
		}
		at := keep[committed]
		if at == nil && new[s] != nil {
			at = new[s][committed]
		}
		if row[committed] == nil && at != nil {
			if err := db.exec("UPDATE events SET committed = ? WHERE id = ?", at, row[0]); err != nil {
				return err
			}
		}
	}
	for _, key := range t.keys {
		s := says(t.rows[key])
		if is[s] != nil || was[s] != nil {
			continue
		}
		row := new[s]
		is[s] = row
		q := "INSERT INTO events (" + t.list(t.cols[1:], "%s", ", ") + ") VALUES (?" + strings.Repeat(", ?", len(t.cols)-2) + ")"
		if err := db.exec(q, row[1:]...); err != nil {
			return err
		}
	}
	return nil
}

func quote(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }
