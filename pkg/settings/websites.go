package settings

import (
	"context"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// webSitesSchema is the migration for what sites were allowed and refused
// (Chromium's profile.content_settings.exceptions): a row for each site and
// kind, such as local-network. An answer is allow, block or, if a question was
// only closed, "" with how often.
const webSitesSchema = `
CREATE TABLE IF NOT EXISTS web_site_settings (
	site       TEXT NOT NULL,
	kind       TEXT NOT NULL,
	answer     TEXT NOT NULL DEFAULT '',
	closed     INTEGER NOT NULL DEFAULT 0,
	changed_at INTEGER NOT NULL,
	PRIMARY KEY (site, kind)
) WITHOUT ROWID;
`

// WebSiteSetting is what a site was told about one kind of permission.
type WebSiteSetting struct {
	Site, Kind string
	Answer     string // allow, block or ""
	Closed     int    // how often the question was closed without an answer
	Changed    time.Time
}

// WebSiteSettings lists them all, by site.
func (s *Store) WebSiteSettings(ctx context.Context) ([]WebSiteSetting, error) {
	var out []WebSiteSetting
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT site, kind, answer, closed, changed_at FROM web_site_settings ORDER BY site, kind`, func(st *sqlite3.Stmt) {
			out = append(out, WebSiteSetting{st.ColumnText(0), st.ColumnText(1), st.ColumnText(2), st.ColumnInt(3), time.Unix(st.ColumnInt64(4), 0)})
		})
	})
	if err == errNoDB || noTable(err) {
		return nil, nil
	}
	return out, err
}

// WebSiteSettingPut keeps one; without an answer and never closed it goes.
func (s *Store) WebSiteSettingPut(ctx context.Context, w WebSiteSetting) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if w.Answer == "" && w.Closed == 0 {
			return eachRow(db, `DELETE FROM web_site_settings WHERE site = ? AND kind = ?`, nil, w.Site, w.Kind)
		}
		return eachRow(db, `INSERT OR REPLACE INTO web_site_settings(site, kind, answer, closed, changed_at) VALUES(?, ?, ?, ?, ?)`, nil,
			w.Site, w.Kind, w.Answer, w.Closed, w.Changed.Unix())
	})
}
