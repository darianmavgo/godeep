package query

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"godeep/apps/sqlitestudio/introspect"
)

// CellKind categorizes a SQLite value for type-aware rendering.
type CellKind int

const (
	KindNull CellKind = iota
	KindInt
	KindFloat
	KindText
	KindBlob
)

// Cell is a single formatted value in a result grid.
type Cell struct {
	Kind CellKind
	Raw  any
	Text string
}

// Result holds the output of a table page fetch or arbitrary SQL execution.
type Result struct {
	Columns      []string
	Rows         [][]Cell
	TotalRows    int64
	RowsAffected int64
	Duration     time.Duration
	SQL          string
	HasRows      bool
}

// PageRequest specifies how to fetch a page of a table or view.
type PageRequest struct {
	Table    string
	Filter   string
	SortCol  string
	SortDesc bool
	Limit    int
	Offset   int64
}

// FetchTablePage fetches a page of rows plus the total matching row count.
func FetchTablePage(ctx context.Context, conn *sql.DB, req PageRequest) (*Result, error) {
	if conn == nil {
		return nil, fmt.Errorf("no database open")
	}
	if req.Limit <= 0 {
		req.Limit = 200
	}
	if req.Offset < 0 {
		req.Offset = 0
	}

	tbl := introspect.QuoteIdent(req.Table)
	whereClause := ""
	if f := strings.TrimSpace(req.Filter); f != "" {
		whereClause = " WHERE " + f
	}

	orderClause := ""
	if sc := strings.TrimSpace(req.SortCol); sc != "" {
		dir := "ASC"
		if req.SortDesc {
			dir = "DESC"
		}
		orderClause = fmt.Sprintf(" ORDER BY %s %s", introspect.QuoteIdent(sc), dir)
	}

	start := time.Now()

	var total int64
	countSQL := "SELECT COUNT(*) FROM " + tbl + whereClause
	if err := conn.QueryRowContext(ctx, countSQL).Scan(&total); err != nil {
		return nil, fmt.Errorf("count rows: %w", err)
	}

	pageSQL := fmt.Sprintf("SELECT * FROM %s%s%s LIMIT %d OFFSET %d", tbl, whereClause, orderClause, req.Limit, req.Offset)
	res, err := queryRows(ctx, conn, pageSQL)
	if err != nil {
		return nil, err
	}
	res.TotalRows = total
	res.Duration = time.Since(start)
	res.SQL = pageSQL
	return res, nil
}

// ExecuteSQL runs an arbitrary SQL statement and returns rows or affected count.
func ExecuteSQL(ctx context.Context, conn *sql.DB, sqlText string) (*Result, error) {
	if conn == nil {
		return nil, fmt.Errorf("no database open")
	}
	trimmed := strings.TrimSpace(sqlText)
	if trimmed == "" {
		return nil, fmt.Errorf("empty SQL statement")
	}

	start := time.Now()
	upper := strings.ToUpper(trimmed)
	isQuery := strings.HasPrefix(upper, "SELECT") ||
		strings.HasPrefix(upper, "PRAGMA") ||
		strings.HasPrefix(upper, "EXPLAIN") ||
		strings.HasPrefix(upper, "WITH") ||
		strings.HasPrefix(upper, "VALUES")

	if isQuery {
		res, err := queryRows(ctx, conn, trimmed)
		if err != nil {
			return nil, err
		}
		res.TotalRows = int64(len(res.Rows))
		res.Duration = time.Since(start)
		res.SQL = trimmed
		return res, nil
	}

	execRes, err := conn.ExecContext(ctx, trimmed)
	if err != nil {
		return nil, err
	}
	affected, _ := execRes.RowsAffected()
	return &Result{
		RowsAffected: affected,
		Duration:     time.Since(start),
		SQL:          trimmed,
		HasRows:      false,
	}, nil
}

func queryRows(ctx context.Context, conn *sql.DB, queryStr string) (*Result, error) {
	rows, err := conn.QueryContext(ctx, queryStr)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	var out [][]Cell
	rawVals := make([]any, len(cols))
	scanArgs := make([]any, len(cols))
	for i := range rawVals {
		scanArgs[i] = &rawVals[i]
	}

	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		row := make([]Cell, len(cols))
		for i, v := range rawVals {
			row[i] = formatCell(v)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &Result{
		Columns: cols,
		Rows:    out,
		HasRows: true,
	}, nil
}

func formatCell(v any) Cell {
	if v == nil {
		return Cell{Kind: KindNull, Text: "NULL"}
	}
	switch x := v.(type) {
	case int64:
		return Cell{Kind: KindInt, Raw: x, Text: fmt.Sprintf("%d", x)}
	case float64:
		return Cell{Kind: KindFloat, Raw: x, Text: fmt.Sprintf("%g", x)}
	case []byte:
		return Cell{Kind: KindBlob, Raw: x, Text: fmt.Sprintf("<BLOB %d B>", len(x))}
	case string:
		return Cell{Kind: KindText, Raw: x, Text: x}
	case time.Time:
		return Cell{Kind: KindText, Raw: x, Text: x.Format(time.RFC3339)}
	default:
		return Cell{Kind: KindText, Raw: x, Text: fmt.Sprintf("%v", x)}
	}
}
