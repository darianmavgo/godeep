// Package tableshell implements TableShell: a zsh-like interactive shell
// backed by SQLite where stdin, stdout, and stderr create rows with an
// invisible stream column, tabular command output creates 1-level nested
// SQLite tables, history is a query over the rows table, and storage is
// bounded by a 4 GiB LRU cache.
package tableshell

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ncruces/go-sqlite3"

	"godeep/kernel/vfs"
	"godeep/pkg/sqlvfs"
)

// DefaultMaxBytes is the default 4 GiB LRU cache limit for TableShell history
// and nested output tables.
const DefaultMaxBytes int64 = 4 << 30

// Stream kinds stored in the invisible stream column of ts_rows.
const (
	StreamStdin  = "stdin"
	StreamStdout = "stdout"
	StreamStderr = "stderr"
	StreamMeta   = "meta"
)

// Row is one record in ts_rows. Stream is the invisible column next to Content.
type Row struct {
	ID         int64
	SessionID  string
	CmdID      int64
	Stream     string
	Content    string
	ChildTable string
	Size       int64
	Used       int64
	Created    time.Time
}

// NestedTable describes a 1-level nested SQLite table created from tabular stdout.
type NestedTable struct {
	Name        string
	ParentRowID int64
	CmdID       int64
	Columns     []string
	RowCount    int64
	Size        int64
	Used        int64
	Created     time.Time
}

// CacheStats reports current SQLite cache usage.
type CacheStats struct {
	TotalBytes int64
	MaxBytes   int64
	RowCount   int64
	TableCount int64
}

// Store owns the TableShell SQLite database (either on a VFS volume such as
// GODEEPDATA:godeep/godeep.db or in-memory when no volume is mounted).
type Store struct {
	mu           sync.Mutex
	db           *sqlite3.Conn
	vfsReg       *sqlvfs.VFS
	maxBytes     int64
	lastUse      int64
	currentTable string
}

// OpenMemory opens an in-memory TableShell SQLite store.
func OpenMemory() (*Store, error) {
	db, err := sqlite3.Open(":memory:")
	if err != nil {
		return nil, fmt.Errorf("tableshell: open memory db: %w", err)
	}
	s := &Store{db: db, maxBytes: DefaultMaxBytes}
	if err := s.initSchema(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// OpenVolume opens the TableShell tables inside file (e.g. "godeep/godeep.db")
// on vol using pkg/sqlvfs.
func OpenVolume(vol vfs.Volume, file string) (*Store, error) {
	v, err := sqlvfs.Register(vol)
	if err != nil {
		return nil, fmt.Errorf("tableshell: register sqlvfs: %w", err)
	}
	db, err := sqlite3.Open(v.URI(file))
	if err != nil {
		v.Close()
		return nil, fmt.Errorf("tableshell: open %s: %w", file, err)
	}
	s := &Store{db: db, vfsReg: v, maxBytes: DefaultMaxBytes}
	if err := s.initSchema(); err != nil {
		db.Close()
		v.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying SQLite connection and VFS registration.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if s.db != nil {
		err = s.db.Close()
		s.db = nil
	}
	if s.vfsReg != nil {
		s.vfsReg.Close()
		s.vfsReg = nil
	}
	return err
}

// SetMaxBytes sets the LRU cache ceiling in bytes (default DefaultMaxBytes = 4 GiB).
func (s *Store) SetMaxBytes(n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n > 0 {
		s.maxBytes = n
	}
}

// MaxBytes returns the configured LRU cache ceiling in bytes.
func (s *Store) MaxBytes() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maxBytes
}

// CurrentTable returns the name of the currently displayed nested SQLite table,
// or "" if none is active.
func (s *Store) CurrentTable() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.currentTable
}

func (s *Store) nextUseLocked() int64 {
	n := time.Now().UnixNano()
	if n <= s.lastUse {
		n = s.lastUse + 1
	}
	s.lastUse = n
	return n
}

func (s *Store) initSchema() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Exec(`
		CREATE TABLE IF NOT EXISTS ts_rows (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id  TEXT NOT NULL,
			cmd_id      INTEGER NOT NULL,
			stream      TEXT NOT NULL,
			content     TEXT NOT NULL,
			child_table TEXT NOT NULL DEFAULT '',
			size        INTEGER NOT NULL,
			used        INTEGER NOT NULL,
			created     TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS ts_rows_lru ON ts_rows (used);
		CREATE INDEX IF NOT EXISTS ts_rows_stream ON ts_rows (stream, id);
		CREATE INDEX IF NOT EXISTS ts_rows_cmd ON ts_rows (cmd_id, id);

		CREATE TABLE IF NOT EXISTS ts_tables (
			name          TEXT PRIMARY KEY,
			parent_row_id INTEGER NOT NULL,
			cmd_id        INTEGER NOT NULL,
			columns       TEXT NOT NULL,
			row_count     INTEGER NOT NULL,
			size          INTEGER NOT NULL,
			used          INTEGER NOT NULL,
			created       TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS ts_tables_lru ON ts_tables (used);
	`)
}

// AppendRow inserts a row into ts_rows with the invisible stream column and
// enforces the LRU cache ceiling.
func (s *Store) AppendRow(ctx context.Context, sessionID string, cmdID int64, stream, content string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return 0, errors.New("tableshell: store closed")
	}
	s.db.SetInterrupt(ctx)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	used := s.nextUseLocked()
	sz := int64(len(content) + len(stream) + len(sessionID) + 64)

	st, _, err := s.db.Prepare(`INSERT INTO ts_rows (session_id, cmd_id, stream, content, child_table, size, used, created) VALUES (?, ?, ?, ?, '', ?, ?, ?)`)
	if err != nil {
		return 0, err
	}
	defer st.Close()
	st.BindText(1, sessionID)
	st.BindInt64(2, cmdID)
	st.BindText(3, stream)
	st.BindText(4, content)
	st.BindInt64(5, sz)
	st.BindInt64(6, used)
	st.BindText(7, now)
	if err := st.Exec(); err != nil {
		return 0, err
	}
	id := s.db.LastInsertRowID()
	if err := s.evictLRULocked(); err != nil {
		return id, err
	}
	return id, nil
}

// CreateNestedTable creates a 1-level nested SQLite table `ts_out_<parentRowID>`
// for tabular stdout, populates it with rows, links it to parentRowID in ts_rows,
// sets it as the currently displayed table, and enforces the LRU cache ceiling.
func (s *Store) CreateNestedTable(ctx context.Context, parentRowID, cmdID int64, tbl *ParsedTable) (string, error) {
	if tbl == nil || len(tbl.Headers) == 0 {
		return "", errors.New("tableshell: empty table")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return "", errors.New("tableshell: store closed")
	}
	s.db.SetInterrupt(ctx)

	tableName := fmt.Sprintf("ts_out_%d", parentRowID)
	colNames := sanitizeColumns(tbl.Headers)

	var colDefs []string
	colDefs = append(colDefs, "row_id INTEGER PRIMARY KEY AUTOINCREMENT")
	for _, c := range colNames {
		colDefs = append(colDefs, fmt.Sprintf("%s TEXT NOT NULL DEFAULT ''", quoteIdent(c)))
	}
	createSQL := fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (%s)", quoteIdent(tableName), strings.Join(colDefs, ", "))
	if err := s.db.Exec(createSQL); err != nil {
		return "", fmt.Errorf("tableshell: create %s: %w", tableName, err)
	}

	var placeholders []string
	var quotedCols []string
	for _, c := range colNames {
		quotedCols = append(quotedCols, quoteIdent(c))
		placeholders = append(placeholders, "?")
	}
	insertSQL := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)",
		quoteIdent(tableName), strings.Join(quotedCols, ", "), strings.Join(placeholders, ", "))

	var totalSize int64 = 128
	st, _, err := s.db.Prepare(insertSQL)
	if err != nil {
		return "", err
	}
	defer st.Close()

	for _, r := range tbl.Rows {
		st.Reset()
		st.ClearBindings()
		for i := range colNames {
			val := ""
			if i < len(r) {
				val = r[i]
			}
			st.BindText(i+1, val)
			totalSize += int64(len(val)) + 8
		}
		if err := st.Exec(); err != nil {
			return "", err
		}
	}

	colsJSON, _ := json.Marshal(colNames)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	used := s.nextUseLocked()

	metaSt, _, err := s.db.Prepare(`INSERT OR REPLACE INTO ts_tables (name, parent_row_id, cmd_id, columns, row_count, size, used, created) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return "", err
	}
	defer metaSt.Close()
	metaSt.BindText(1, tableName)
	metaSt.BindInt64(2, parentRowID)
	metaSt.BindInt64(3, cmdID)
	metaSt.BindText(4, string(colsJSON))
	metaSt.BindInt64(5, int64(len(tbl.Rows)))
	metaSt.BindInt64(6, totalSize)
	metaSt.BindInt64(7, used)
	metaSt.BindText(8, now)
	if err := metaSt.Exec(); err != nil {
		return "", err
	}

	updSt, _, err := s.db.Prepare(`UPDATE ts_rows SET child_table = ?, used = ? WHERE id = ?`)
	if err != nil {
		return "", err
	}
	defer updSt.Close()
	updSt.BindText(1, tableName)
	updSt.BindInt64(2, used)
	updSt.BindInt64(3, parentRowID)
	if err := updSt.Exec(); err != nil {
		return "", err
	}

	// Maintain a convenience SQLite view `current` pointing at the active nested table.
	_ = s.db.Exec(`DROP VIEW IF EXISTS current`)
	_ = s.db.Exec(fmt.Sprintf(`CREATE VIEW current AS SELECT * FROM %s`, quoteIdent(tableName)))
	s.currentTable = tableName

	if err := s.evictLRULocked(); err != nil {
		return tableName, err
	}
	return tableName, nil
}

// History queries ts_rows (defaulting to stream="stdin" if stream=="" is passed,
// or all streams if stream=="all"), returning up to limit rows in chronological order.
func (s *Store) History(ctx context.Context, stream, grep string, limit int) ([]Row, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errors.New("tableshell: store closed")
	}
	s.db.SetInterrupt(ctx)
	if stream == "" {
		stream = StreamStdin
	}
	if limit <= 0 {
		limit = 100
	}

	var conds []string
	var binds []string
	if stream != "all" {
		conds = append(conds, "stream = ?")
		binds = append(binds, stream)
	}
	if grep != "" {
		conds = append(conds, "content LIKE ?")
		binds = append(binds, "%"+grep+"%")
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}

	query := fmt.Sprintf(`
		SELECT id, session_id, cmd_id, stream, content, child_table, size, used, created
		FROM (
			SELECT id, session_id, cmd_id, stream, content, child_table, size, used, created
			FROM ts_rows %s
			ORDER BY id DESC
			LIMIT ?
		)
		ORDER BY id ASC`, where)

	st, _, err := s.db.Prepare(query)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	for i, b := range binds {
		st.BindText(i+1, b)
	}
	st.BindInt64(len(binds)+1, int64(limit))

	var rows []Row
	var ids []int64
	for st.Step() {
		created, _ := time.Parse(time.RFC3339Nano, st.ColumnText(8))
		r := Row{
			ID:         st.ColumnInt64(0),
			SessionID:  st.ColumnText(1),
			CmdID:      st.ColumnInt64(2),
			Stream:     st.ColumnText(3),
			Content:    st.ColumnText(4),
			ChildTable: st.ColumnText(5),
			Size:       st.ColumnInt64(6),
			Used:       st.ColumnInt64(7),
			Created:    created,
		}
		rows = append(rows, r)
		ids = append(ids, r.ID)
	}
	if err := st.Err(); err != nil {
		return nil, err
	}

	// Touch LRU timestamp on accessed rows.
	if len(ids) > 0 {
		used := s.nextUseLocked()
		touchSt, _, err := s.db.Prepare(`UPDATE ts_rows SET used = ? WHERE id = ?`)
		if err == nil {
			defer touchSt.Close()
			for _, id := range ids {
				touchSt.Reset()
				touchSt.BindInt64(1, used)
				touchSt.BindInt64(2, id)
				_ = touchSt.Exec()
			}
		}
	}
	return rows, nil
}

// ListTables returns all currently stored 1-level nested tables.
func (s *Store) ListTables(ctx context.Context) ([]NestedTable, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errors.New("tableshell: store closed")
	}
	s.db.SetInterrupt(ctx)
	st, _, err := s.db.Prepare(`SELECT name, parent_row_id, cmd_id, columns, row_count, size, used, created FROM ts_tables ORDER BY parent_row_id DESC`)
	if err != nil {
		return nil, err
	}
	defer st.Close()

	var out []NestedTable
	for st.Step() {
		var cols []string
		_ = json.Unmarshal([]byte(st.ColumnText(3)), &cols)
		created, _ := time.Parse(time.RFC3339Nano, st.ColumnText(7))
		out = append(out, NestedTable{
			Name:        st.ColumnText(0),
			ParentRowID: st.ColumnInt64(1),
			CmdID:       st.ColumnInt64(2),
			Columns:     cols,
			RowCount:    st.ColumnInt64(4),
			Size:        st.ColumnInt64(5),
			Used:        st.ColumnInt64(6),
			Created:     created,
		})
	}
	return out, st.Err()
}

// Query executes a SQL statement against the TableShell SQLite database and
// returns column names and stringified rows.
func (s *Store) Query(ctx context.Context, sqlText string) ([]string, [][]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, nil, errors.New("tableshell: store closed")
	}
	s.db.SetInterrupt(ctx)

	st, _, err := s.db.Prepare(strings.TrimSpace(sqlText))
	if err != nil {
		return nil, nil, err
	}
	if st == nil {
		return nil, nil, nil
	}
	defer st.Close()

	n := st.ColumnCount()
	cols := make([]string, n)
	for i := range cols {
		cols[i] = st.ColumnName(i)
	}
	var rows [][]string
	for st.Step() {
		row := make([]string, n)
		for i := range row {
			if st.ColumnType(i) == sqlite3.NULL {
				row[i] = "NULL"
			} else {
				row[i] = st.ColumnText(i)
			}
		}
		rows = append(rows, row)
	}
	if err := st.Err(); err != nil {
		return nil, nil, err
	}
	return cols, rows, nil
}

// Stats returns current cache size, limit, row count, and nested table count.
func (s *Store) Stats(ctx context.Context) (CacheStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return CacheStats{}, errors.New("tableshell: store closed")
	}
	s.db.SetInterrupt(ctx)
	var st CacheStats
	st.MaxBytes = s.maxBytes

	q1, _, err := s.db.Prepare(`SELECT COUNT(*), COALESCE(SUM(size), 0) FROM ts_rows`)
	if err != nil {
		return st, err
	}
	if q1.Step() {
		st.RowCount = q1.ColumnInt64(0)
		st.TotalBytes += q1.ColumnInt64(1)
	}
	q1.Close()

	q2, _, err := s.db.Prepare(`SELECT COUNT(*), COALESCE(SUM(size), 0) FROM ts_tables`)
	if err != nil {
		return st, err
	}
	if q2.Step() {
		st.TableCount = q2.ColumnInt64(0)
		st.TotalBytes += q2.ColumnInt64(1)
	}
	q2.Close()

	return st, nil
}

// evictLRULocked deletes least-recently-used rows (and drops their nested tables)
// until total stored bytes <= s.maxBytes.
func (s *Store) evictLRULocked() error {
	total := s.totalBytesLocked()
	if total <= s.maxBytes {
		return nil
	}
	for total > s.maxBytes {
		st, _, err := s.db.Prepare(`SELECT id, child_table, size FROM ts_rows ORDER BY used ASC, id ASC LIMIT 16`)
		if err != nil {
			return err
		}
		type victim struct {
			id    int64
			child string
			size  int64
		}
		var victims []victim
		for st.Step() {
			victims = append(victims, victim{
				id:    st.ColumnInt64(0),
				child: st.ColumnText(1),
				size:  st.ColumnInt64(2),
			})
		}
		st.Close()
		if len(victims) == 0 {
			break
		}
		for _, v := range victims {
			if total <= s.maxBytes {
				break
			}
			if v.child != "" {
				var tblSize int64
				q, _, err := s.db.Prepare(`SELECT size FROM ts_tables WHERE name = ?`)
				if err == nil {
					q.BindText(1, v.child)
					if q.Step() {
						tblSize = q.ColumnInt64(0)
					}
					q.Close()
				}
				_ = s.db.Exec(fmt.Sprintf(`DROP TABLE IF EXISTS %s`, quoteIdent(v.child)))
				delT, _, err := s.db.Prepare(`DELETE FROM ts_tables WHERE name = ?`)
				if err == nil {
					delT.BindText(1, v.child)
					_ = delT.Exec()
					delT.Close()
				}
				if s.currentTable == v.child {
					_ = s.db.Exec(`DROP VIEW IF EXISTS current`)
					s.currentTable = ""
				}
				total -= tblSize
			}
			delR, _, err := s.db.Prepare(`DELETE FROM ts_rows WHERE id = ?`)
			if err != nil {
				return err
			}
			delR.BindInt64(1, v.id)
			_ = delR.Exec()
			delR.Close()
			total -= v.size
		}
	}
	return nil
}

func (s *Store) totalBytesLocked() int64 {
	var total int64
	if q, _, err := s.db.Prepare(`SELECT COALESCE(SUM(size), 0) FROM ts_rows`); err == nil {
		if q.Step() {
			total += q.ColumnInt64(0)
		}
		q.Close()
	}
	if q, _, err := s.db.Prepare(`SELECT COALESCE(SUM(size), 0) FROM ts_tables`); err == nil {
		if q.Step() {
			total += q.ColumnInt64(0)
		}
		q.Close()
	}
	return total
}

func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func sanitizeColumns(headers []string) []string {
	seen := make(map[string]int, len(headers))
	out := make([]string, len(headers))
	for i, h := range headers {
		clean := strings.TrimSpace(h)
		var b strings.Builder
		for _, r := range clean {
			switch {
			case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_':
				b.WriteRune(r)
			case r == '%' || r == '-' || r == ' ' || r == '/':
				b.WriteRune('_')
			}
		}
		name := strings.Trim(b.String(), "_")
		if name == "" || (name[0] >= '0' && name[0] <= '9') {
			name = fmt.Sprintf("col_%d", i+1)
		}
		name = strings.ToLower(name)
		if name == "row_id" {
			name = "col_row_id"
		}
		if n := seen[name]; n > 0 {
			seen[name] = n + 1
			name = fmt.Sprintf("%s_%d", name, n+1)
		} else {
			seen[name] = 1
		}
		out[i] = name
	}
	return out
}
