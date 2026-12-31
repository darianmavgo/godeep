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
	IsPK    bool
}

type banquetCell struct {
	ID     string
	Text   string
	Full   string
	Width  int
	IsNum  bool
	IsBlob bool
	IsNull bool
	IsNA   bool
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
	RangeText    string
	Elapsed      string
	SQLQuery     string
	ClauseInfo   string
	Error        string
	InspectTitle string
	InspectText  string
	HasInspect   bool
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

func defaultBanquetDBPath() string {
	return "apps.db"
}

func defaultBanquetURL() string {
	if u := strings.TrimSpace(os.Getenv("GODEEP_BANQUET_URL")); u != "" {
		return u
	}
	return "apps.db;nav_items[0:50]"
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
			dbPath = defaultBanquetDBPath()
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

	case id == "banquet_inspect_close":
		sharedBanquetState.mu.Lock()
		sharedBanquetState.data.HasInspect = false
		sharedBanquetState.data.InspectTitle = ""
		sharedBanquetState.data.InspectText = ""
		sharedBanquetState.mu.Unlock()
		return "", nil

	case id == "banquet_browse_dir":
		sharedBanquetState.mu.Lock()
		dbPath := sharedBanquetState.data.DBPath
		sharedBanquetState.mu.Unlock()
		dir := filepath.ToSlash(filepath.Dir(dbPath))
		if dir == "" || dir == "." {
			dir = "docs"
		}
		s.evalBanquet(ctx, dir, true)
		return "Folder: " + dir, nil

	case strings.HasPrefix(id, "banquet_cell_"):
		parts := strings.Split(strings.TrimPrefix(id, "banquet_cell_"), "_")
		if len(parts) == 2 {
			rIdx, err1 := strconv.Atoi(parts[0])
			cIdx, err2 := strconv.Atoi(parts[1])
			sharedBanquetState.mu.Lock()
			if err1 == nil && err2 == nil && rIdx >= 0 && rIdx < len(sharedBanquetState.data.Rows) && cIdx >= 0 && cIdx < len(sharedBanquetState.data.Rows[rIdx].Cells) {
				// If viewing a folder collection, clicking any cell opens that DB!
				if sharedBanquetState.data.Table == "databases" && len(sharedBanquetState.data.Rows[rIdx].Cells) >= 4 {
					targetDB := sharedBanquetState.data.Rows[rIdx].Cells[3].Full
					sharedBanquetState.mu.Unlock()
					s.evalBanquet(ctx, targetDB+"[0:50]", true)
					return "Open: " + targetDB, nil
				}
				colName := ""
				if cIdx < len(sharedBanquetState.data.Columns) {
					colName = sharedBanquetState.data.Columns[cIdx].Name
				}
				cell := sharedBanquetState.data.Rows[rIdx].Cells[cIdx]
				sharedBanquetState.data.HasInspect = true
				sharedBanquetState.data.InspectTitle = fmt.Sprintf("Row %d · %s", sharedBanquetState.data.Rows[rIdx].Num, colName)
				sharedBanquetState.data.InspectText = cell.Full
			}
			sharedBanquetState.mu.Unlock()
		}
		return "", nil

	case id == "banquet_prev" || id == "banquet_next":
		sharedBanquetState.mu.Lock()
		curURL := sharedBanquetState.url
		sharedBanquetState.mu.Unlock()
		b, err := banquet.ParseBanquet(curURL)
		if err != nil {
			return "", nil
		}
		limit := 50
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
		if strings.EqualFold(filepath.Base(cleanPath), "apps.db") {
			cand := defaultAppsDBPath()
			if _, err := os.Stat(cand); err == nil {
				return cand, nil
			}
		}
		if strings.EqualFold(filepath.Base(cleanPath), "godeep.db") {
			for _, base := range []string{os.Getenv("LOCALAPPDATA"), func() string { d, _ := os.UserConfigDir(); return d }()} {
				if base == "" {
					continue
				}
				cand := filepath.Join(base, "GoDeep", "User Data", "godeep", "godeep.db")
				if _, err := os.Stat(cand); err == nil {
					return cand, nil
				}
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
	// Restore Windows drive letter (e.g. C:\...) if banquet.ParseBanquet parsed it as a URL scheme.
	if len(rawURL) >= 3 && ((rawURL[0] >= 'A' && rawURL[0] <= 'Z') || (rawURL[0] >= 'a' && rawURL[0] <= 'z')) && rawURL[1] == ':' && (rawURL[2] == '\\' || rawURL[2] == '/') {
		if !filepath.IsAbs(dbPath) {
			if semi := strings.IndexByte(rawURL, ';'); semi > 0 {
				dbPath = rawURL[:semi]
			} else if br := strings.IndexByte(rawURL, '['); br > 0 {
				dbPath = rawURL[:br]
			} else {
				dbPath = rawURL
			}
		}
	}
	if dbPath == "" {
		out.Error = "No dataset path in Banquet URL (example: docs/progress.db;progress[0:25])"
		s.commitBanquetState(rawURL, out, pushHistory)
		return
	}
	out.DBPath = dbPath

	if strings.EqualFold(filepath.Base(dbPath), "apps.db") {
		_, _ = s.ensureAppsDB(ctx)
	}

	var db *sqlite3.Conn
	var cleanup func()
	if strings.Contains(dbPath, ":") && !filepath.IsAbs(dbPath) {
		db, cleanup, err = s.openSQLite(ctx, dbPath)
	} else {
		var resolved string
		resolved, err = resolveLocalDBPath(dbPath)
		if err == nil {
			if fi, statErr := os.Stat(resolved); statErr == nil && fi.IsDir() {
				s.evalBanquetCollection(rawURL, dbPath, resolved, start, pushHistory)
				return
			}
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

	limit := 50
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

	// Discover primary keys via PRAGMA table_info.
	pkCols := map[string]bool{}
	if stPK, _, pkErr := db.Prepare("PRAGMA table_info(" + quoteIdent(table) + ")"); pkErr == nil {
		for stPK.Step() {
			if stPK.ColumnInt(5) > 0 {
				pkCols[strings.ToLower(stPK.ColumnText(1))] = true
			}
		}
		_ = stPK.Close()
	}

	// Fast total row count for the table/filter.
	totalCount := -1
	countSQL := "SELECT COUNT(*) FROM " + quoteIdent(table)
	if strings.TrimSpace(b.Where) != "" {
		countSQL += " WHERE " + b.Where
	}
	if stCnt, _, cntErr := db.Prepare(countSQL); cntErr == nil {
		if stCnt.Step() {
			totalCount = stCnt.ColumnInt(0)
		}
		_ = stCnt.Close()
	}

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
		isPK := pkCols[strings.ToLower(name)]
		w := len(label)*9 + 28
		if isPK {
			w += 28
		}
		if w < 90 {
			w = 90
		}
		colWidths[i] = w
		out.Columns = append(out.Columns, banquetCol{
			Name:    name,
			Label:   label,
			ID:      "banquet_col_" + sanitizeXAMLName(name),
			SortDir: sortDir,
			IsPK:    isPK,
		})
	}

	rowIdx := 0
	for st.Step() {
		rowIdx++
		cells := make([]banquetCell, colCount)
		for i := 0; i < colCount; i++ {
			cells[i] = formatBanquetCell(st, i)
			cells[i].ID = fmt.Sprintf("banquet_cell_%d_%d", rowIdx-1, i)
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
		if totalCount >= 0 {
			out.RangeText = fmt.Sprintf("Rows %d–%d of %s", offset+1, offset+out.RowCount, formatIntThousands(int64(totalCount)))
		} else {
			out.RangeText = fmt.Sprintf("Rows %d–%d", offset+1, offset+out.RowCount)
		}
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

func (s *hostIPCService) evalBanquetCollection(rawURL, displayDir, resolvedDir string, start time.Time, pushHistory bool) {
	out := banquetViewData{
		URL:    rawURL,
		DBPath: displayDir,
		Table:  "databases",
		Columns: []banquetCol{
			{Name: "name", Label: "name", ID: "banquet_col_name", Width: 220, IsPK: true},
			{Name: "size", Label: "size", ID: "banquet_col_size", Width: 120},
			{Name: "modified", Label: "modified", ID: "banquet_col_modified", Width: 180},
			{Name: "path", Label: "path", ID: "banquet_col_path", Width: 280},
		},
	}
	entries, err := os.ReadDir(resolvedDir)
	if err != nil {
		out.Error = err.Error()
		s.commitBanquetState(rawURL, out, pushHistory)
		return
	}
	rowIdx := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext != ".db" && ext != ".sqlite" && ext != ".sqlite3" {
			continue
		}
		info, _ := e.Info()
		sizeStr := ""
		modStr := ""
		if info != nil {
			sizeStr = formatIntThousands(info.Size()) + " B"
			modStr = info.ModTime().Format("2006-01-02 15:04")
		}
		relPath := filepath.ToSlash(filepath.Join(displayDir, e.Name()))
		rowIdx++
		out.Rows = append(out.Rows, banquetRow{
			Num: rowIdx,
			Alt: rowIdx%2 == 0,
			Cells: []banquetCell{
				{ID: fmt.Sprintf("banquet_cell_%d_0", rowIdx-1), Text: e.Name(), Full: e.Name(), Width: 224},
				{ID: fmt.Sprintf("banquet_cell_%d_1", rowIdx-1), Text: sizeStr, Full: sizeStr, Width: 124, IsNum: true},
				{ID: fmt.Sprintf("banquet_cell_%d_2", rowIdx-1), Text: modStr, Full: modStr, Width: 184},
				{ID: fmt.Sprintf("banquet_cell_%d_3", rowIdx-1), Text: relPath, Full: relPath, Width: 284},
			},
		})
	}
	out.RowCount = len(out.Rows)
	out.HasRows = out.RowCount > 0
	out.Empty = out.RowCount == 0
	out.RangeText = fmt.Sprintf("%d databases", out.RowCount)
	out.Elapsed = fmt.Sprintf("%d µs", time.Since(start).Microseconds())
	out.ClauseInfo = "collection=" + displayDir + "  ·  click any row to open"
	s.commitBanquetState(rawURL, out, pushHistory)
}

func (s *hostIPCService) commitBanquetState(rawURL string, out banquetViewData, pushHistory bool) {
	sharedBanquetState.mu.Lock()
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
	sharedBanquetState.mu.Unlock()
	if pushHistory {
		sharedAppState.pushHistory(rawURL)
	}
}

func formatBanquetCell(st *sqlite3.Stmt, col int) banquetCell {
	switch st.ColumnType(col) {
	case sqlite3.NULL:
		return banquetCell{Text: "NULL", Full: "NULL", IsNull: true}
	case sqlite3.BLOB:
		n := len(st.ColumnRawBlob(col))
		txt := fmt.Sprintf("<BLOB: %d bytes>", n)
		return banquetCell{Text: txt, Full: txt, IsBlob: true}
	case sqlite3.INTEGER:
		v := st.ColumnInt64(col)
		txt := formatIntThousands(v)
		return banquetCell{Text: txt, Full: strconv.FormatInt(v, 10), IsNum: true}
	case sqlite3.FLOAT:
		txt := strconv.FormatFloat(st.ColumnFloat(col), 'f', -1, 64)
		return banquetCell{Text: txt, Full: txt, IsNum: true}
	default:
		full := st.ColumnText(col)
		s := strings.ReplaceAll(full, "\r\n", " ")
		s = strings.ReplaceAll(s, "\n", " ")
		s = strings.ReplaceAll(s, "\r", " ")
		isNA := strings.EqualFold(strings.TrimSpace(s), "n/a")
		if len(s) > 80 {
			s = s[:77] + "..."
		}
		return banquetCell{Text: s, Full: full, IsNA: isNA}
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
