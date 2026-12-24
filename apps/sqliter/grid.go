package sqliter

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs/memdb"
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
}

// maxCellText is how much of a TEXT value a cell keeps.
const maxCellText = 240

var memdbSeq atomic.Int64

// Query runs b on the SQLite file data, read-only, in memory
// (ncruces' memdb VFS, which runs on godeep too). It takes data over:
// don't use it afterwards. An empty b.Table means the first table.
func Query(data []byte, b Banquet) (*Grid, error) {
	name := fmt.Sprintf("sqliter-%d.db", memdbSeq.Add(1))
	memdb.Create(name, data)
	defer memdb.Delete(name)
	conn, err := sqlite3.OpenFlags("file:/"+name+"?vfs=memdb", sqlite3.OPEN_READONLY|sqlite3.OPEN_URI)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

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
	first := true
	err = each(conn, q, args, func(s *sqlite3.Stmt) {
		n := s.ColumnCount()
		if first {
			for i := range n {
				g.Columns = append(g.Columns, s.ColumnName(i))
			}
			first = false
		}
		row := make([]Cell, n)
		for i := range n {
			switch s.ColumnType(i) {
			case sqlite3.NULL:
				row[i] = Cell{Text: "NULL", Null: true}
			case sqlite3.BLOB:
				row[i] = Cell{Text: fmt.Sprintf("BLOB %d bytes", len(s.ColumnRawBlob(i))), Blob: true}
			default:
				t := s.ColumnText(i)
				if len(t) > maxCellText {
					t = t[:maxCellText] + "…"
				}
				ty := s.ColumnType(i)
				row[i] = Cell{Text: strings.Join(strings.Fields(t), " "), Number: ty == sqlite3.INTEGER || ty == sqlite3.FLOAT}
			}
		}
		g.Rows = append(g.Rows, row)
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
func each(conn *sqlite3.Conn, q string, args []string, row func(*sqlite3.Stmt)) error {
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
