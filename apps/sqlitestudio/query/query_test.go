package query_test

import (
	"context"
	"path/filepath"
	"testing"

	"godeep/apps/sqlitestudio/db"
	"godeep/apps/sqlitestudio/introspect"
	"godeep/apps/sqlitestudio/query"
)

func TestLocalSQLiteEndToEnd(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "local_test.sqlite")

	mgr := db.NewManager()
	defer mgr.Close()

	if err := mgr.Open(ctx, dbPath, false); err != nil {
		t.Fatalf("open db: %v", err)
	}

	_, err := query.ExecuteSQL(ctx, mgr.DB(), `
		CREATE TABLE users (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			score REAL,
			raw BLOB
		);
	`)
	if err != nil {
		t.Fatalf("create table: %v", err)
	}

	res, err := query.ExecuteSQL(ctx, mgr.DB(), `
		INSERT INTO users (name, score, raw) VALUES
			('Alice', 99.5, X'DEADBEEF'),
			('Bob', NULL, NULL),
			('Charlie', 42.0, X'0102');
	`)
	if err != nil {
		t.Fatalf("insert rows: %v", err)
	}
	if res.RowsAffected != 3 {
		t.Fatalf("expected 3 rows affected, got %d", res.RowsAffected)
	}

	sc, err := introspect.Load(ctx, mgr.DB())
	if err != nil {
		t.Fatalf("introspect: %v", err)
	}
	if len(sc.Tables) != 1 || sc.Tables[0].Name != "users" || sc.Tables[0].RowCount != 3 {
		t.Fatalf("unexpected schema: %+v", sc.Tables)
	}

	page, err := query.FetchTablePage(ctx, mgr.DB(), query.PageRequest{
		Table:    "users",
		Filter:   "score IS NOT NULL",
		SortCol:  "score",
		SortDesc: true,
		Limit:    10,
		Offset:   0,
	})
	if err != nil {
		t.Fatalf("fetch page: %v", err)
	}
	if page.TotalRows != 2 || len(page.Rows) != 2 {
		t.Fatalf("expected 2 filtered rows, got total=%d len=%d", page.TotalRows, len(page.Rows))
	}
	if page.Rows[0][1].Text != "Alice" || page.Rows[0][3].Kind != query.KindBlob {
		t.Fatalf("unexpected first row: %+v", page.Rows[0])
	}

	// Re-open in Read-Only mode and verify writes are rejected.
	if err := mgr.Open(ctx, dbPath, true); err != nil {
		t.Fatalf("reopen read-only: %v", err)
	}
	if _, err := query.ExecuteSQL(ctx, mgr.DB(), `DELETE FROM users`); err == nil {
		t.Fatalf("expected error on write in read-only mode")
	}
}
