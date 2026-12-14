package kernel

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/darianmavgo/banquet"
	"github.com/ncruces/go-sqlite3"
)

type banquetCol struct {
	Name    string
	Label   string
	ID      string
	SortDir string
	Width   int
}

type banquetCell struct {
	Text   string
	Width  int
	IsNum  bool
	IsBlob bool
	IsNull bool
}

type banquetRow struct {
	Num   int
	Alt   bool
	Cells []banquetCell
}

type banquetTablePill struct {
	Name   string
	ID     string
	Active bool
}

type banquetViewData struct {
	URL        string
	DBPath     string
	Table      string
	Tables     []banquetTablePill
	Columns    []banquetCol
	Rows       []banquetRow
	RowCount   int
	HasRows    bool
	Empty      bool
	CanBack    bool
	CanFwd     bool
	CanPrev    bool
	CanNext    bool
	RangeText  string
	Elapsed    string
	SQLQuery   string
	ClauseInfo string
	Error      string
}

type banquetState struct {
	mu      sync.Mutex
	url     string
	history []string
	histIdx int
	data    banquetViewData
	loaded  bool
}

var sharedBanquetState = &banquetState{
	url:     defaultBanquetURL(),
	histIdx: -1,
}

func defaultBanquetURL() string {
	if u := strings.TrimSpace(os.Getenv("GODEEP_BANQUET_URL")); u != "" {
		return u
	}
	return "docs/progress.db;capabilities[0:25]"
}

func (s *hostIPCService) banquetData(ctx context.Context) banquetViewData {
	sharedBanquetState.mu.Lock()
	loaded := sharedBanquetState.loaded
	curURL := sharedBanquetState.url
	sharedBanquetState.mu.Unlock()
	if !loaded {
		s.evalBanquet(ctx, curURL, true)
	}
	sharedBanquetState.mu.Lock()
	defer sharedBanquetState.mu.Unlock()
	return sharedBanquetState.data
}

func (s *hostIPCService) banquetInput(ctx context.Context, id, event, value string) (string, error) {
	switch {
	case id == "banquet_go" || (id == "banquet_bar" && event == "submit"):
		raw := strings.TrimSpace(value)
		if event == "click" {
			raw = strings.TrimSpace(formField(value, "banquet_bar"))
		}
		if raw == "" {
			sharedBanquetState.mu.Lock()
			raw = sharedBanquetState.url
			sharedBanquetState.mu.Unlock()
		}
		s.evalBanquet(ctx, raw, true)
		return "Banquet: " + raw, nil

	case id == "banquet_back":
		sharedBanquetState.mu.Lock()
		if sharedBanquetState.histIdx > 0 {
			sharedBanquetState.histIdx--
			target := sharedBanquetState.history[sharedBanquetState.histIdx]
			sharedBanquetState.mu.Unlock()
			s.evalBanquet(ctx, target, false)
			return "Back: " + target, nil
		}
		sharedBanquetState.mu.Unlock()
		return "", nil

	case id == "banquet_fwd":
		sharedBanquetState.mu.Lock()
		if sharedBanquetState.histIdx+1 < len(sharedBanquetState.history) {
			sharedBanquetState.histIdx++
			target := sharedBanquetState.history[sharedBanquetState.histIdx]
			sharedBanquetState.mu.Unlock()
			s.evalBanquet(ctx, target, false)
			return "Forward: " + target, nil
		}
		sharedBanquetState.mu.Unlock()
		return "", nil

	case strings.HasPrefix(id, "banquet_tbl_"):
		tbl := strings.TrimPrefix(id, "banquet_tbl_")
		sharedBanquetState.mu.Lock()
		dbPath := sharedBanquetState.data.DBPath
		sharedBanquetState.mu.Unlock()
		if dbPath == "" {
			dbPath = "docs/progress.db"
		}
		target := fmt.Sprintf("%s;%s[0:25]", dbPath, tbl)
		s.evalBanquet(ctx, target, true)
		return "Table: " + tbl, nil

	case strings.HasPrefix(id, "banquet_col_"):
		col := strings.TrimPrefix(id, "banquet_col_")
		sharedBanquetState.mu.Lock()
		dbPath := sharedBanquetState.data.DBPath
		tbl := sharedBanquetState.data.Table
		curCols := sharedBanquetState.data.Columns
		sharedBanquetState.mu.Unlock()
		dir := "+"
		for _, c := range curCols {
			if c.Name == col && c.SortDir == "ASC" {
				dir = "-"
				break
			}
		}
		target := fmt.Sprintf("%s;%s;%s%s[0:25]", dbPath, tbl, dir, col)
		s.evalBanquet(ctx, target, true)
		return "Sort: " + dir + col, nil

	case id == "banquet_prev" || id == "banquet_next":
		sharedBanquetState.mu.Lock()
		curURL := sharedBanquetState.url
		sharedBanquetState.mu.Unlock()
		b, err := banquet.ParseBanquet(curURL)
		if err != nil {
			return "", nil
		}
		limit := 25
		if v, err := strconv.Atoi(b.Limit); err == nil && v > 0 {
			limit = v
		}
		offset := 0
		if v, err := strconv.Atoi(b.Offset); err == nil && v >= 0 {
			offset = v
		}
		if id == "banquet_prev" {
			offset -= limit
			if offset < 0 {
				offset = 0
			}
		} else {
			offset += limit
		}
		target := buildBanquetURL(b.DataSetPath, b.Table, b.OrderBy, b.SortDirection, offset, offset+limit)
		s.evalBanquet(ctx, target, true)
		return fmt.Sprintf("Page %d..%d", offset+1, offset+limit), nil
	}
	return "", nil
}

func buildBanquetURL(dbPath, table, orderBy, sortDir string, start, end int) string {
	var sb strings.Builder
	sb.WriteString(dbPath)
	if table != "" {
		sb.WriteString(";")
		sb.WriteString(table)
	}
	if orderBy != "" {
		sb.WriteString(";")
		if strings.EqualFold(sortDir, "DESC") {
			sb.WriteString("-")
		} else {
			sb.WriteString("+")
		}
		sb.WriteString(orderBy)
	}
	sb.WriteString(fmt.Sprintf("[%d:%d]", start, end))
	return sb.String()
}

func resolveLocalDBPath(dbPath string) (string, error) {
	cleanPath := filepath.Clean(dbPath)
	if _, err := os.Stat(cleanPath); err == nil {
		return cleanPath, nil
	}
	if !filepath.IsAbs(cleanPath) {
		// Walk up from executable dir and working dir (e.g. bin/windows-amd64 -> repo root).
		var roots []string
		if wd, err := os.Getwd(); err == nil {
			roots = append(roots, wd)
		}
		if exe, err := os.Executable(); err == nil {
			roots = append(roots, filepath.Dir(exe))
		}
		for _, root := range roots {
			dir := root
			for i := 0; i < 4; i++ {
				cand := filepath.Join(dir, cleanPath)
				if _, err := os.Stat(cand); err == nil {
					return cand, nil
				}
				parent := filepath.Dir(dir)
				if parent == dir {
					break
				}
				dir = parent
			}
		}
	}
	return "", fmt.Errorf("cannot open %s: file not found", dbPath)
}

func (s *hostIPCService) evalBanquet(ctx context.Context, rawURL string, pushHistory bool) {
	start := time.Now()
	rawURL = strings.TrimSpace(rawURL)

	out := banquetViewData{
		URL: rawURL,
	}

	b, err := banquet.ParseBanquet(rawURL)
	if err != nil {
		out.Error = "Parse error: " + err.Error()
		s.commitBanquetState(rawURL, out, pushHistory)
		return
	}

	dbPath := strings.TrimSpace(b.DataSetPath)
	if dbPath == "" {
		out.Error = "No dataset path in Banquet URL (example: docs/progress.db;progress[0:25])"
		s.commitBanquetState(rawURL, out, pushHistory)
		return
	}
	out.DBPath = dbPath

	var db *sqlite3.Conn
	var cleanup func()
	if strings.Contains(dbPath, ":") && !filepath.IsAbs(dbPath) {
		db, cleanup, err = s.openSQLite(ctx, dbPath)
	} else {
		var resolved string
		resolved, err = resolveLocalDBPath(dbPath)
		if err == nil {
			uri := "file:" + filepath.ToSlash(resolved) + "?mode=ro"
			db, err = sqlite3.Open(uri)
			if err == nil {
				cleanup = func() { _ = db.Close() }
			}
		}
	}
	if err != nil {
		out.Error = err.Error()
		s.commitBanquetState(rawURL, out, pushHistory)
		return
	}
	defer cleanup()

	// Discover tables in the database.
	var tableNames []string
	if st, _, prepErr := db.Prepare(`SELECT name FROM sqlite_schema WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name`); prepErr == nil {
		for st.Step() {
			tableNames = append(tableNames, st.ColumnText(0))
		}
		_ = st.Close()
	}

	table := strings.TrimSpace(b.Table)
	if table == "" && len(tableNames) > 0 {
		table = tableNames[0]
	}
	out.Table = table
	for _, tn := range tableNames {
		out.Tables = append(out.Tables, banquetTablePill{
			Name:   tn,
			ID:     "banquet_tbl_" + sanitizeXAMLName(tn),
			Active: tn == table,
		})
	}

	if table == "" {
		out.Error = "No tables found in " + dbPath
		s.commitBanquetState(rawURL, out, pushHistory)
		return
	}

	// Build SELECT query from parsed Banquet clauses.
	colsExpr := "*"
	if len(b.Select) > 0 && !(len(b.Select) == 1 && b.Select[0] == "*") {
		quoted := make([]string, 0, len(b.Select))
		for _, c := range b.Select {
			quoted = append(quoted, quoteIdent(c))
		}
		colsExpr = strings.Join(quoted, ", ")
	}

	limit := 25
	if v, err := strconv.Atoi(b.Limit); err == nil && v > 0 {
		limit = v
	}
	offset := 0
	if v, err := strconv.Atoi(b.Offset); err == nil && v >= 0 {
		offset = v
	}

	var q strings.Builder
	q.WriteString("SELECT ")
	q.WriteString(colsExpr)
	q.WriteString(" FROM ")
	q.WriteString(quoteIdent(table))
	if strings.TrimSpace(b.Where) != "" {
		q.WriteString(" WHERE ")
		q.WriteString(b.Where)
	}
	if strings.TrimSpace(b.GroupBy) != "" {
		q.WriteString(" GROUP BY ")
		q.WriteString(b.GroupBy)
	}
	if strings.TrimSpace(b.Having) != "" {
		q.WriteString(" HAVING ")
		q.WriteString(b.Having)
	}
	if strings.TrimSpace(b.OrderBy) != "" {
		q.WriteString(" ORDER BY ")
		q.WriteString(quoteIdent(b.OrderBy))
		if strings.EqualFold(b.SortDirection, "DESC") {
			q.WriteString(" DESC")
		} else {
			q.WriteString(" ASC")
		}
	}
	q.WriteString(fmt.Sprintf(" LIMIT %d OFFSET %d", limit, offset))
	out.SQLQuery = q.String()

	st, _, err := db.Prepare(out.SQLQuery)
	if err != nil {
		out.Error = "SQL error: " + err.Error()
		s.commitBanquetState(rawURL, out, pushHistory)
		return
	}
	defer st.Close()

	colCount := st.ColumnCount()
	colWidths := make([]int, colCount)
	for i := 0; i < colCount; i++ {
		name := st.ColumnName(i)
		label := name
		sortDir := ""
		if strings.EqualFold(name, b.OrderBy) {
			if strings.EqualFold(b.SortDirection, "DESC") {
				sortDir = "DESC"
				label = name + " ▼"
			} else {
				sortDir = "ASC"
				label = name + " ▲"
			}
		}
		w := len(label)*9 + 28
		if w < 90 {
			w = 90
		}
		colWidths[i] = w
		out.Columns = append(out.Columns, banquetCol{
			Name:    name,
			Label:   label,
			ID:      "banquet_col_" + sanitizeXAMLName(name),
			SortDir: sortDir,
		})
	}

	rowIdx := 0
	for st.Step() {
		rowIdx++
		cells := make([]banquetCell, colCount)
		for i := 0; i < colCount; i++ {
			cells[i] = formatBanquetCell(st, i)
			cw := len(cells[i].Text)*8 + 20
			if cw > colWidths[i] {
				colWidths[i] = cw
			}
		}
		out.Rows = append(out.Rows, banquetRow{
			Num:   offset + rowIdx,
			Alt:   rowIdx%2 == 0,
			Cells: cells,
		})
	}
	for i := range colWidths {
		if colWidths[i] > 280 {
			colWidths[i] = 280
		}
		out.Columns[i].Width = colWidths[i]
	}
	for r := range out.Rows {
		for i := range out.Rows[r].Cells {
			out.Rows[r].Cells[i].Width = colWidths[i] + 4
		}
	}
	if err := st.Err(); err != nil {
		out.Error = "Step error: " + err.Error()
	}

	out.RowCount = len(out.Rows)
	out.HasRows = out.RowCount > 0
	out.Empty = out.RowCount == 0 && out.Error == ""
	out.CanPrev = offset > 0
	out.CanNext = out.RowCount >= limit
	if out.HasRows {
		out.RangeText = fmt.Sprintf("Rows %d–%d", offset+1, offset+out.RowCount)
	} else {
		out.RangeText = "0 rows"
	}

	dur := time.Since(start)
	if dur < time.Millisecond {
		out.Elapsed = fmt.Sprintf("%d µs", dur.Microseconds())
	} else {
		out.Elapsed = fmt.Sprintf("%.1f ms", float64(dur.Microseconds())/1000.0)
	}

	var clauses []string
	clauses = append(clauses, "table="+table)
	if b.Where != "" {
		clauses = append(clauses, "where="+b.Where)
	}
	if b.OrderBy != "" {
		clauses = append(clauses, "order="+b.OrderBy+" "+b.SortDirection)
	}
	clauses = append(clauses, fmt.Sprintf("slice=[%d:%d]", offset, offset+limit))
	out.ClauseInfo = strings.Join(clauses, "  ·  ")

	s.commitBanquetState(rawURL, out, pushHistory)
}

func (s *hostIPCService) commitBanquetState(rawURL string, out banquetViewData, pushHistory bool) {
	sharedBanquetState.mu.Lock()
	defer sharedBanquetState.mu.Unlock()
	if pushHistory {
		if sharedBanquetState.histIdx < len(sharedBanquetState.history)-1 {
			sharedBanquetState.history = sharedBanquetState.history[:sharedBanquetState.histIdx+1]
		}
		if len(sharedBanquetState.history) == 0 || sharedBanquetState.history[len(sharedBanquetState.history)-1] != rawURL {
			sharedBanquetState.history = append(sharedBanquetState.history, rawURL)
			sharedBanquetState.histIdx = len(sharedBanquetState.history) - 1
		}
	}
	out.CanBack = sharedBanquetState.histIdx > 0
	out.CanFwd = sharedBanquetState.histIdx >= 0 && sharedBanquetState.histIdx < len(sharedBanquetState.history)-1
	sharedBanquetState.url = rawURL
	sharedBanquetState.data = out
	sharedBanquetState.loaded = true
}

func formatBanquetCell(st *sqlite3.Stmt, col int) banquetCell {
	switch st.ColumnType(col) {
	case sqlite3.NULL:
		return banquetCell{Text: "NULL", IsNull: true}
	case sqlite3.BLOB:
		n := len(st.ColumnRawBlob(col))
		return banquetCell{Text: fmt.Sprintf("<BLOB: %d bytes>", n), IsBlob: true}
	case sqlite3.INTEGER:
		return banquetCell{Text: formatIntThousands(st.ColumnInt64(col)), IsNum: true}
	case sqlite3.FLOAT:
		return banquetCell{Text: strconv.FormatFloat(st.ColumnFloat(col), 'f', -1, 64), IsNum: true}
	default:
		s := st.ColumnText(col)
		s = strings.ReplaceAll(s, "\r\n", " ")
		s = strings.ReplaceAll(s, "\n", " ")
		s = strings.ReplaceAll(s, "\r", " ")
		if len(s) > 80 {
			s = s[:77] + "..."
		}
		return banquetCell{Text: s}
	}
}

func formatIntThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var out []byte
	rem := len(s) % 3
	if rem > 0 {
		out = append(out, s[:rem]...)
	}
	for i := rem; i < len(s); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, s[i:i+3]...)
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

func quoteIdent(ident string) string {
	return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
}

func sanitizeXAMLName(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	return sb.String()
}
