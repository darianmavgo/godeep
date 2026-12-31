//go:build !godeep

package kernel

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

var (
	appsDBMu     sync.Mutex
	appsDBSeeded bool
)

func openAppsSQL(dbPath string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, err
	}
	return sql.Open("sqlite", dbPath)
}

func (s *hostIPCService) ensureAppsDB(ctx context.Context) (string, error) {
	dbPath := defaultAppsDBPath()
	appsDBMu.Lock()
	already := appsDBSeeded
	appsDBMu.Unlock()
	if already {
		if _, err := os.Stat(dbPath); err == nil {
			return dbPath, nil
		}
	}

	db, err := openAppsSQL(dbPath)
	if err != nil {
		return "", err
	}
	defer db.Close()

	schema := `
CREATE TABLE IF NOT EXISTS nav_items (
	id         TEXT PRIMARY KEY,
	label      TEXT NOT NULL,
	icon_glyph TEXT NOT NULL,
	icon_uri   TEXT NOT NULL DEFAULT '',
	address    TEXT NOT NULL,
	category   TEXT NOT NULL,
	summary    TEXT NOT NULL,
	sort_order INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS apps (
	id       TEXT PRIMARY KEY,
	title    TEXT NOT NULL,
	category TEXT NOT NULL,
	summary  TEXT NOT NULL,
	address  TEXT NOT NULL
);
CREATE VIRTUAL TABLE IF NOT EXISTS apps_fts USING fts5(
	kind,
	id,
	title,
	category,
	summary,
	address,
	tokenize='porter unicode61'
);`
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return "", err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM nav_items; DELETE FROM apps; DELETE FROM apps_fts;`); err != nil {
		return "", err
	}
	for _, n := range builtinNavItems() {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO nav_items(id, label, icon_glyph, icon_uri, address, category, summary, sort_order) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
			n.ID, n.Label, n.IconGlyph, n.IconURI, n.Address, n.Category, n.Summary, n.SortOrder,
		); err != nil {
			return "", err
		}
	}
	for _, a := range builtinDesktopApps() {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO apps(id, title, category, summary, address) VALUES(?, ?, ?, ?, ?)`,
			a.ID, a.Title, a.Category, a.Summary, a.Address,
		); err != nil {
			return "", err
		}
	}
	for _, e := range s.collectSearchEntries(ctx) {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO apps_fts(kind, id, title, category, summary, address) VALUES(?, ?, ?, ?, ?, ?)`,
			e.Kind, e.ID, e.Title, e.Category, e.Summary, e.Address,
		); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}

	appsDBMu.Lock()
	appsDBSeeded = true
	appsDBMu.Unlock()
	return dbPath, nil
}

func (s *hostIPCService) loadNavItems(ctx context.Context, activePage string) []navItem {
	dbPath, err := s.ensureAppsDB(ctx)
	if err == nil {
		if db, err := openAppsSQL(dbPath); err == nil {
			defer db.Close()
			rows, qErr := db.QueryContext(ctx, `SELECT id, label, icon_glyph, icon_uri, address, category, summary, sort_order FROM nav_items ORDER BY sort_order`)
			if qErr == nil {
				defer rows.Close()
				var out []navItem
				for rows.Next() {
					var n navItem
					if rows.Scan(&n.ID, &n.Label, &n.IconGlyph, &n.IconURI, &n.Address, &n.Category, &n.Summary, &n.SortOrder) == nil {
						n.HasIconURI = n.IconURI != ""
						n.Active = n.ID == activePage
						out = append(out, n)
					}
				}
				if len(out) > 0 {
					return out
				}
			}
		}
	}
	out := builtinNavItems()
	for i := range out {
		out[i].Active = out[i].ID == activePage
	}
	return out
}

func ftsMatchExpr(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	var terms []string
	for _, f := range fields {
		var clean strings.Builder
		for _, r := range f {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
				clean.WriteRune(r)
			}
		}
		if s := clean.String(); s != "" {
			terms = append(terms, `"`+s+`"*`)
		}
	}
	return strings.Join(terms, " ")
}

func (s *hostIPCService) searchAppsFTS(ctx context.Context, query string) ([]appSearchHit, error) {
	dbPath, err := s.ensureAppsDB(ctx)
	if err != nil {
		return nil, err
	}
	db, err := openAppsSQL(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	expr := ftsMatchExpr(query)
	var rows *sql.Rows
	if expr == "" {
		rows, err = db.QueryContext(ctx,
			`SELECT kind, id, title, category, summary, address FROM apps_fts WHERE kind IN ('nav','app') LIMIT 30`)
	} else {
		rows, err = db.QueryContext(ctx,
			`SELECT kind, id, title, category, summary, address FROM apps_fts WHERE apps_fts MATCH ? ORDER BY bm25(apps_fts) LIMIT 50`,
			expr)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []appSearchHit
	for rows.Next() {
		var h appSearchHit
		if err := rows.Scan(&h.Kind, &h.ID, &h.Title, &h.Category, &h.Summary, &h.Address); err != nil {
			continue
		}
		h.ActionID = "search_open_" + h.Kind + "_" + encodeHexID(h.ID)
		out = append(out, h)
	}
	return out, nil
}

func encodeHexID(s string) string {
	const hexdigits = "0123456789abcdef"
	var b strings.Builder
	b.Grow(len(s) * 2)
	for i := 0; i < len(s); i++ {
		b.WriteByte(hexdigits[s[i]>>4])
		b.WriteByte(hexdigits[s[i]&0x0f])
	}
	return b.String()
}
