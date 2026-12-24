package settings

import (
	"context"
	"errors"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// webDownloadsSchema is the migration that says which site led to a download.
// The table itself is of webSchema.
const webDownloadsSchema = `
CREATE TABLE IF NOT EXISTS web_download_sites (
	id        INTEGER PRIMARY KEY, -- of web_downloads
	initiator TEXT NOT NULL
);
`

// WebDownload is a file that the browser saved, or couldn't.
type WebDownload struct {
	ID        int64
	URL, Name string
	Path      string // where it was saved
	Bytes     int
	Type      string // its media type
	Failed    string // why it wasn't saved; "" if it was
	From      string // the origin of the page that led to it, if a person did
	Start     time.Time
}

const downloadDone = "completed"

// WebDownloads lists them, the latest first.
func (s *Store) WebDownloads(ctx context.Context, limit int) ([]WebDownload, error) {
	var out []WebDownload
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT id, url, filename, save_path, bytes, mime, status, coalesce(initiator, ''), started_at FROM web_downloads LEFT JOIN web_download_sites USING (id) ORDER BY started_at DESC, id DESC LIMIT ?`, func(st *sqlite3.Stmt) {
			d := WebDownload{ID: st.ColumnInt64(0), URL: st.ColumnText(1), Name: st.ColumnText(2), Path: st.ColumnText(3), Bytes: st.ColumnInt(4),
				Type: st.ColumnText(5), Failed: st.ColumnText(6), From: st.ColumnText(7), Start: time.Unix(st.ColumnInt64(8), 0)}
			if d.Failed == downloadDone {
				d.Failed = ""
			}
			out = append(out, d)
		}, limit)
	})
	if errors.Is(err, errNoDB) || noTable(err) {
		return nil, nil
	}
	return out, err
}

// WebDownloadPut adds one.
func (s *Store) WebDownloadPut(ctx context.Context, d WebDownload, end time.Time) error {
	status := d.Failed
	if status == "" {
		status = downloadDone
	}
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		err := eachRow(db, `INSERT INTO web_downloads(url, filename, save_path, bytes, mime, status, started_at, completed_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`, nil,
			d.URL, d.Name, d.Path, d.Bytes, d.Type, status, d.Start.Unix(), end.Unix())
		if err != nil || d.From == "" {
			return err
		}
		return eachRow(db, `INSERT OR REPLACE INTO web_download_sites(id, initiator) VALUES(?, ?)`, nil, db.LastInsertRowID(), d.From)
	})
}

// WebDownloadForget takes one off the list, or with 0 all. The files stay.
func (s *Store) WebDownloadForget(ctx context.Context, id int64) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if err := eachRow(db, `DELETE FROM web_downloads WHERE ?1 = 0 OR id = ?1`, nil, id); err != nil {
			return err
		}
		return exec(db, `DELETE FROM web_download_sites WHERE id NOT IN (SELECT id FROM web_downloads)`)
	})
}
