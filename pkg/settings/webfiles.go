package settings

import (
	"context"

	"github.com/ncruces/go-sqlite3"
)

// webFilesSchema is the migration for the private files of sites
// (navigator.storage.getDirectory), a row for each file and directory. A path
// is the names from the root on, with "/" between them.
const webFilesSchema = `
CREATE TABLE IF NOT EXISTS web_files (
	origin   TEXT NOT NULL,
	path     TEXT NOT NULL,
	dir      INTEGER NOT NULL,
	modified INTEGER NOT NULL,
	data     BLOB NOT NULL,
	PRIMARY KEY (origin, path)
);
DROP VIEW IF EXISTS web_files_list;
CREATE VIEW web_files_list AS
	SELECT origin, path, dir, length(data) AS size, datetime(modified / 1000, 'unixepoch') AS modified FROM web_files;
`

// WebFile is a file or directory that a site keeps.
type WebFile struct {
	Path     string
	Dir      bool
	Modified int64 // milliseconds since 1970
	Size     int64
	Data     []byte
}

// WebFiles lists what origin keeps, without the data.
func (s *Store) WebFiles(ctx context.Context, origin string) ([]WebFile, error) {
	var out []WebFile
	err := s.webFiles(ctx, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT path, dir, modified, length(data) FROM web_files WHERE origin = ? ORDER BY path`, func(st *sqlite3.Stmt) {
			out = append(out, WebFile{Path: st.ColumnText(0), Dir: st.ColumnInt(1) != 0, Modified: st.ColumnInt64(2), Size: st.ColumnInt64(3)})
		}, origin)
	})
	return out, err
}

// WebFileData reads a file of origin.
func (s *Store) WebFileData(ctx context.Context, origin, path string) ([]byte, error) {
	var out []byte
	err := s.webFiles(ctx, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT data FROM web_files WHERE origin = ? AND path = ?`, func(st *sqlite3.Stmt) { out = st.ColumnBlob(0, nil) }, origin, path)
	})
	return out, err
}

func (s *Store) webFiles(ctx context.Context, fn func(*sqlite3.Conn) error) error {
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		have := false
		if err := eachRow(db, `SELECT 1 FROM sqlite_schema WHERE name = 'web_files'`, func(*sqlite3.Stmt) { have = true }); err != nil || !have {
			return err
		}
		return fn(db)
	})
	if err == errNoDB {
		return nil
	}
	return err
}

// SaveWebFiles keeps files of origin, after taking away those at the paths gone.
func (s *Store) SaveWebFiles(ctx context.Context, origin string, gone []string, files []WebFile) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		for _, p := range gone {
			if err := eachRow(db, `DELETE FROM web_files WHERE origin = ? AND path = ?`, nil, origin, p); err != nil {
				return err
			}
		}
		for _, f := range files {
			dir := 0
			if f.Dir {
				dir = 1
			}
			if err := eachRow(db, `INSERT OR REPLACE INTO web_files(origin, path, dir, modified, data) VALUES(?, ?, ?, ?, ?)`, nil, origin, f.Path, dir, f.Modified, f.Data); err != nil {
				return err
			}
		}
		if len(files) == 0 {
			return nil
		}
		return siteChanged(db, origin)
	})
}
