package sqliter

import (
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// Grid is one Banquet query's result on a SQLite file: what sqlswift's
// grid shows, and the dataset's tables for its navigator.
type Grid struct {
	Banquet Banquet
	Tables  []TableInfo
	Columns []string
	Rows    [][]Cell
	Total   int64         // rows matching the conditions
	SQL     string        // the query that read Rows
	Took    time.Duration // reading Rows and Total
	Changed int64         // rows that Run changed
}

// TableInfo is a table or view of the dataset.
type TableInfo struct {
	Name string
	View bool
	Rows int64 // -1: not counted (a view)
}

// Cell is one value, as text.
type Cell struct {
	Text   string
	Null   bool
	Blob   bool
	Number bool
	Long   string // the whole text, where Text isn't
	Cut    bool   // nor is Long, as the grid has too much
}

// Whole is the text of c as the file has it, unless it is Cut.
func (c Cell) Whole() string {
	if c.Long != "" {
		return c.Long
	}
	return c.Text
}

// maxCellText is how much of a TEXT value a cell keeps.
const maxCellText = 240

// Query runs b on conn. An empty b.Table means the first table.
func Query(conn *DB, b Banquet) (*Grid, error) {
	g := &Grid{Banquet: b}
	if err := each(conn, `SELECT name, type FROM sqlite_schema WHERE type IN ('table','view') AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY type = 'view', name`, nil, func(s *sqlite3.Stmt) {
		g.Tables = append(g.Tables, TableInfo{Name: s.ColumnText(0), View: s.ColumnText(1) == "view", Rows: -1})
	}); err != nil {
		return nil, err
	}
	const countUpTo = 200 // tables counted for the navigator
	for i := range g.Tables {
		if t := &g.Tables[i]; !t.View && i < countUpTo {
			_ = each(conn, "SELECT count(*) FROM "+quoteIdent(t.Name), nil, func(s *sqlite3.Stmt) { t.Rows = s.ColumnInt64(0) })
		}
	}
	if g.Banquet.Table == "" {
		for _, t := range g.Tables {
			if !strings.HasPrefix(t.Name, "_") { // _style, _nav: metadata (sqlswift's rule)
				g.Banquet.Table = t.Name
				break
			}
		}
		if g.Banquet.Table == "" && len(g.Tables) > 0 {
			g.Banquet.Table = g.Tables[0].Name
		}
	}
	if g.Banquet.Table == "" {
		return g, nil // no tables
	}
	where, args := g.Banquet.whereSQL()
	if err := each(conn, "SELECT count(*) FROM "+quoteIdent(g.Banquet.Table)+where, args, func(s *sqlite3.Stmt) { g.Total = s.ColumnInt64(0) }); err != nil {
		return nil, err
	}
	q, args := g.Banquet.SQL()
	g.SQL = q
	first, room := true, maxWhole
	err := each(conn, q, args, func(s *sqlite3.Stmt) {
		if first {
			g.Columns, first = columns(s), false
		}
		g.Rows = append(g.Rows, row(s, &room))
	})
	if err != nil {
		return nil, err
	}
	if first { // no rows: still name the columns
		_ = each(conn, "SELECT name FROM pragma_table_info(?)", []string{g.Banquet.Table}, func(s *sqlite3.Stmt) {
			g.Columns = append(g.Columns, s.ColumnText(0))
		})
	}
	return g, nil
}

// each runs q with args bound and calls row for every row.
func each(conn *DB, q string, args []string, row func(*sqlite3.Stmt)) error {
	s, _, err := conn.Prepare(q)
	if err != nil {
		return err
	}
	defer s.Close()
	for i, a := range args {
		if err := s.BindText(i+1, a); err != nil {
			return err
		}
	}
	for s.Step() {
		row(s)
	}
	return s.Err()
}
