package settings

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// A document (the doc app, apps/doc) is tables: one row per line in its
// lines table, content_doc<ID> (pos, text, style, content_table), and for
// each line that is a table of two or more columns a table of its own,
// content_doc<ID>_table<N> (pos, style, c1..cN). Every table holding a
// document's words starts with "content_". style is the line's (or the
// table row's) look, which the editor shows but never as text. Tables
// don't nest: a content table's cells are text.
type Doc struct {
	ID      int64
	Title   string
	Lines   []DocLine
	Created time.Time
	Updated time.Time
}

// DocLine is one row of the lines table: text, or a table (Table != nil,
// Text unused).
type DocLine struct {
	Text  string
	Style string
	Table *DocTable
}

// DocTable is a content table: Cols columns (two or more), a row each.
// Name is its SQLite table ("" until first saved).
type DocTable struct {
	Name string
	Cols int
	Rows []DocRow
}

// DocRow is one row of a content table; Cells has Cols entries.
type DocRow struct {
	Style string
	Cells []string
}

// DocInfo is a document in the list, without its lines.
type DocInfo struct {
	ID         int64
	Title      string
	LinesTable string
	Updated    time.Time
}

// MinTableCols: a table of one column is just lines.
const MinTableCols = 2

// MaxTableCols bounds a content table's width (SQLite allows 2000 columns).
const MaxTableCols = 64

func docLinesTable(id int64) string { return "content_doc" + strconv.FormatInt(id, 10) }

var docTableName = regexp.MustCompile(`^content_doc([0-9]+)_table([0-9]+)$`)

// Docs lists the documents, most recently changed first.
func (s *Store) Docs(ctx context.Context) ([]DocInfo, error) {
	var out []DocInfo
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT id, title, lines_table, updated FROM documents ORDER BY updated DESC, id DESC`)
		if err != nil {
			return err
		}
		defer st.Close()
		for st.Step() {
			d := DocInfo{ID: st.ColumnInt64(0), Title: st.ColumnText(1), LinesTable: st.ColumnText(2)}
			d.Updated, _ = time.Parse(time.RFC3339Nano, st.ColumnText(3))
			out = append(out, d)
		}
		return st.Err()
	})
	if errors.Is(err, errNoDB) || noTable(err) {
		return nil, nil
	}
	return out, err
}

// NewDoc makes a document of one empty line.
func (s *Store) NewDoc(ctx context.Context, title string) (*Doc, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, errors.New("doc: a document needs a title")
	}
	now := time.Now().UTC()
	d := &Doc{Title: title, Lines: []DocLine{{}}, Created: now, Updated: now}
	err := s.tx(ctx, true, func(db *sqlite3.Conn) error {
		// The id comes first: the lines table is named after it.
		st, _, err := db.Prepare(`SELECT coalesce(max(id), 0) + 1 FROM documents`)
		if err != nil {
			return err
		}
		if st.Step() {
			d.ID = st.ColumnInt64(0)
		}
		st.Close()
		ts := now.Format(time.RFC3339Nano)
		if err := exec(db, `INSERT INTO documents (id, title, lines_table, created, updated) VALUES (?, ?, ?, ?, ?)`,
			strconv.FormatInt(d.ID, 10), title, docLinesTable(d.ID), ts, ts); err != nil {
			return err
		}
		return writeDocLines(db, d)
	})
	if err != nil {
		return nil, err
	}
	return d, nil
}

// Doc reads document id with its lines and tables.
func (s *Store) Doc(ctx context.Context, id int64) (*Doc, error) {
	var d *Doc
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		var err error
		d, err = readDoc(db, id)
		return err
	})
	if errors.Is(err, errNoDB) || noTable(err) {
		return nil, fmt.Errorf("doc: no document %d", id)
	}
	return d, err
}

// FindDoc is the document titled title (case ignored), newest first.
func (s *Store) FindDoc(ctx context.Context, title string) (*Doc, bool, error) {
	all, err := s.Docs(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, d := range all {
		if strings.EqualFold(d.Title, strings.TrimSpace(title)) {
			doc, err := s.Doc(ctx, d.ID)
			return doc, err == nil, err
		}
	}
	return nil, false, nil
}

// SaveDoc writes d whole: its title, every line, and its content tables
// (a table no line names any more is dropped). A new table gets its name
// here, so d's tables have names afterwards.
func (s *Store) SaveDoc(ctx context.Context, d *Doc) error {
	if err := CheckDoc(d); err != nil {
		return err
	}
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		d.Updated = time.Now().UTC()
		st, _, err := db.Prepare(`UPDATE documents SET title = ?, updated = ? WHERE id = ?`)
		if err != nil {
			return err
		}
		st.BindText(1, d.Title)
		st.BindText(2, d.Updated.Format(time.RFC3339Nano))
		st.BindInt64(3, d.ID)
		err = st.Exec()
		st.Close()
		if err != nil {
			return err
		}
		if db.Changes() == 0 {
			return fmt.Errorf("doc: no document %d", d.ID)
		}
		return writeDocLines(db, d)
	})
}

// DeleteDoc removes document id and all its content tables.
func (s *Store) DeleteDoc(ctx context.Context, id int64) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		tables, err := docTables(db, id)
		if err != nil {
			return err
		}
		for _, t := range append(tables, docLinesTable(id)) {
			if err := db.Exec(`DROP TABLE IF EXISTS "` + t + `"`); err != nil {
				return err
			}
		}
		return exec(db, `DELETE FROM documents WHERE id = ?`, strconv.FormatInt(id, 10))
	})
}

// CheckDoc refuses a document the tables can't hold.
func CheckDoc(d *Doc) error {
	if d == nil || d.ID <= 0 {
		return errors.New("doc: no document")
	}
	if strings.TrimSpace(d.Title) == "" {
		return errors.New("doc: a document needs a title")
	}
	if len(d.Lines) == 0 {
		return errors.New("doc: a document has at least one line")
	}
	names := map[string]bool{}
	for i, l := range d.Lines {
		t := l.Table
		if t == nil {
			continue
		}
		if t.Cols < MinTableCols || t.Cols > MaxTableCols {
			return fmt.Errorf("doc: line %d: a table has %d to %d columns, not %d", i+1, MinTableCols, MaxTableCols, t.Cols)
		}
		if len(t.Rows) == 0 {
			return fmt.Errorf("doc: line %d: a table has at least one row", i+1)
		}
		for j, r := range t.Rows {
			if len(r.Cells) != t.Cols {
				return fmt.Errorf("doc: line %d row %d: %d cells in a %d-column table", i+1, j+1, len(r.Cells), t.Cols)
			}
		}
		if t.Name != "" {
			m := docTableName.FindStringSubmatch(t.Name)
			if m == nil || m[1] != strconv.FormatInt(d.ID, 10) {
				return fmt.Errorf("doc: line %d: %q is not one of this document's tables", i+1, t.Name)
			}
			if names[t.Name] {
				return fmt.Errorf("doc: line %d: table %s is used twice", i+1, t.Name)
			}
			names[t.Name] = true
		}
	}
	return nil
}

// docTables lists document id's content tables (not its lines table).
func docTables(db *sqlite3.Conn, id int64) ([]string, error) {
	st, _, err := db.Prepare(`SELECT name FROM sqlite_master WHERE type = 'table' AND name GLOB ?`)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	st.BindText(1, docLinesTable(id)+"_table*")
	var out []string
	for st.Step() {
		if n := st.ColumnText(0); docTableName.MatchString(n) {
			out = append(out, n)
		}
	}
	return out, st.Err()
}

func writeDocLines(db *sqlite3.Conn, d *Doc) error {
	lines := docLinesTable(d.ID)
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS "` + lines + `" (
		pos           INTEGER PRIMARY KEY,
		text          TEXT NOT NULL DEFAULT '',
		style         TEXT NOT NULL DEFAULT '',
		content_table TEXT NOT NULL DEFAULT ''
	)`); err != nil {
		return err
	}
	if err := db.Exec(`DELETE FROM "` + lines + `"`); err != nil {
		return err
	}
	existing, err := docTables(db, d.ID)
	if err != nil {
		return err
	}
	next := 1 // the next free table number
	for _, n := range existing {
		k, _ := strconv.Atoi(docTableName.FindStringSubmatch(n)[2])
		next = max(next, k+1)
	}
	for _, l := range d.Lines {
		if l.Table != nil && l.Table.Name != "" {
			k, _ := strconv.Atoi(docTableName.FindStringSubmatch(l.Table.Name)[2])
			next = max(next, k+1)
		}
	}
	used := map[string]bool{}
	ins, _, err := db.Prepare(`INSERT INTO "` + lines + `" (pos, text, style, content_table) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer ins.Close()
	for i, l := range d.Lines {
		name := ""
		if t := l.Table; t != nil {
			if t.Name == "" {
				t.Name = fmt.Sprintf("%s_table%d", lines, next)
				next++
			}
			name = t.Name
			used[name] = true
			if err := writeDocTable(db, t); err != nil {
				return err
			}
		}
		ins.BindInt64(1, int64(i+1))
		ins.BindText(2, l.Text)
		ins.BindText(3, l.Style)
		ins.BindText(4, name)
		if err := ins.Exec(); err != nil {
			return err
		}
		ins.Reset()
	}
	for _, n := range existing {
		if !used[n] {
			if err := db.Exec(`DROP TABLE IF EXISTS "` + n + `"`); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeDocTable makes t's table anew (its width may have changed).
func writeDocTable(db *sqlite3.Conn, t *DocTable) error {
	if !docTableName.MatchString(t.Name) {
		return fmt.Errorf("doc: bad table name %q", t.Name)
	}
	if err := db.Exec(`DROP TABLE IF EXISTS "` + t.Name + `"`); err != nil {
		return err
	}
	cols := make([]string, t.Cols)
	marks := make([]string, t.Cols)
	for i := range cols {
		cols[i] = fmt.Sprintf("c%d TEXT NOT NULL DEFAULT ''", i+1)
		marks[i] = "?"
	}
	if err := db.Exec(`CREATE TABLE "` + t.Name + `" (pos INTEGER PRIMARY KEY, style TEXT NOT NULL DEFAULT '', ` + strings.Join(cols, ", ") + `)`); err != nil {
		return err
	}
	names := make([]string, t.Cols)
	for i := range names {
		names[i] = fmt.Sprintf("c%d", i+1)
	}
	ins, _, err := db.Prepare(`INSERT INTO "` + t.Name + `" (pos, style, ` + strings.Join(names, ", ") + `) VALUES (?, ?, ` + strings.Join(marks, ", ") + `)`)
	if err != nil {
		return err
	}
	defer ins.Close()
	for i, r := range t.Rows {
		ins.BindInt64(1, int64(i+1))
		ins.BindText(2, r.Style)
		for j, c := range r.Cells {
			ins.BindText(3+j, c)
		}
		if err := ins.Exec(); err != nil {
			return err
		}
		ins.Reset()
	}
	return nil
}

func readDoc(db *sqlite3.Conn, id int64) (*Doc, error) {
	st, _, err := db.Prepare(`SELECT title, lines_table, created, updated FROM documents WHERE id = ?`)
	if err != nil {
		return nil, err
	}
	st.BindInt64(1, id)
	if !st.Step() {
		err := st.Err()
		st.Close()
		if err == nil {
			err = fmt.Errorf("doc: no document %d", id)
		}
		return nil, err
	}
	d := &Doc{ID: id, Title: st.ColumnText(0)}
	lines := st.ColumnText(1)
	d.Created, _ = time.Parse(time.RFC3339Nano, st.ColumnText(2))
	d.Updated, _ = time.Parse(time.RFC3339Nano, st.ColumnText(3))
	st.Close()
	if lines != docLinesTable(id) {
		return nil, fmt.Errorf("doc: document %d names lines table %q", id, lines)
	}
	ls, _, err := db.Prepare(`SELECT text, style, content_table FROM "` + lines + `" ORDER BY pos`)
	if err != nil {
		return nil, err
	}
	defer ls.Close()
	for ls.Step() {
		l := DocLine{Text: ls.ColumnText(0), Style: ls.ColumnText(1)}
		if name := ls.ColumnText(2); name != "" {
			t, err := readDocTable(db, id, name)
			if err != nil {
				return nil, err
			}
			l.Table = t
		}
		d.Lines = append(d.Lines, l)
	}
	if err := ls.Err(); err != nil {
		return nil, err
	}
	if len(d.Lines) == 0 {
		d.Lines = []DocLine{{}}
	}
	return d, nil
}

func readDocTable(db *sqlite3.Conn, id int64, name string) (*DocTable, error) {
	m := docTableName.FindStringSubmatch(name)
	if m == nil || m[1] != strconv.FormatInt(id, 10) {
		return nil, fmt.Errorf("doc: document %d names table %q", id, name)
	}
	st, _, err := db.Prepare(`SELECT * FROM "` + name + `" ORDER BY pos`)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	t := &DocTable{Name: name, Cols: st.ColumnCount() - 2}
	if t.Cols < MinTableCols {
		return nil, fmt.Errorf("doc: table %s has %d columns", name, t.Cols)
	}
	for st.Step() {
		r := DocRow{Style: st.ColumnText(1), Cells: make([]string, t.Cols)}
		for j := range r.Cells {
			r.Cells[j] = st.ColumnText(2 + j)
		}
		t.Rows = append(t.Rows, r)
	}
	if err := st.Err(); err != nil {
		return nil, err
	}
	if len(t.Rows) == 0 {
		t.Rows = []DocRow{{Cells: make([]string, t.Cols)}}
	}
	return t, nil
}
