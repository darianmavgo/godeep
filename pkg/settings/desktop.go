package settings

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// What the desktop keeps beside its style: notifications, the trash's
// record, screenshots and the file index behind search. Each is a table of
// its own (rows people query); single choices (night color, zoom, the
// narrator, sound) are the namespace desktop.prefs.

// DesktopPrefs holds the desktop's choices, one key each: night, zoom,
// narrator, sound, displays, search, mode. View: desktop_prefs.
const DesktopPrefs = "desktop.prefs"

// desktopSchema is the migration for this file's tables.
const desktopSchema = `CREATE TABLE IF NOT EXISTS notifications (
		id      INTEGER PRIMARY KEY,
		app     TEXT NOT NULL,
		title   TEXT NOT NULL,
		body    TEXT NOT NULL DEFAULT '',
		action  TEXT NOT NULL DEFAULT '',
		created TEXT NOT NULL,
		read    INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE IF NOT EXISTS trash (
		id      INTEGER PRIMARY KEY,
		volume  TEXT NOT NULL,
		path    TEXT NOT NULL,
		stored  TEXT NOT NULL,
		dir     INTEGER NOT NULL DEFAULT 0,
		size    INTEGER NOT NULL DEFAULT 0,
		trashed TEXT NOT NULL
	);
	CREATE TABLE IF NOT EXISTS screenshots (
		id      INTEGER PRIMARY KEY,
		name    TEXT NOT NULL,
		created TEXT NOT NULL,
		width   INTEGER NOT NULL,
		height  INTEGER NOT NULL,
		size    INTEGER NOT NULL,
		png     BLOB NOT NULL
	);
	DROP VIEW IF EXISTS screenshot_list;
	CREATE VIEW screenshot_list AS
		SELECT id, name, created, width, height, size FROM screenshots;
	CREATE TABLE IF NOT EXISTS file_index (
		volume   TEXT NOT NULL,
		path     TEXT NOT NULL,
		name     TEXT NOT NULL,
		dir      INTEGER NOT NULL,
		size     INTEGER NOT NULL,
		modified TEXT NOT NULL,
		scan     INTEGER NOT NULL,
		PRIMARY KEY (volume, path)
	) WITHOUT ROWID;
	DROP VIEW IF EXISTS file_index_usage;
	CREATE VIEW file_index_usage AS
		SELECT volume, count(*) AS files, sum(size) AS bytes, max(scan) AS scan FROM file_index GROUP BY volume;
	DROP VIEW IF EXISTS desktop_prefs;
	CREATE VIEW desktop_prefs AS
		SELECT key, value, updated, target FROM settings_all WHERE ns = 'desktop.prefs';`

// desktopModesSchema is the view of the namespace desktop.modes.
const desktopModesSchema = `DROP VIEW IF EXISTS desktop_modes;
	CREATE VIEW desktop_modes AS
		SELECT key AS name,
			json_extract(value, '$.label') AS label,
			json_extract(value, '$.bar') AS bar,
			json_extract(value, '$.profile') AS keys,
			json_extract(value, '$.windows') AS windows,
			key = coalesce((SELECT json_extract(p.value, '$') FROM settings_all p
				WHERE p.ns = 'desktop.prefs' AND p.key = 'mode' LIMIT 1), 'macos') AS active,
			updated, target
		FROM settings_all WHERE ns = 'desktop.modes';`

// audioShotSchema is the migration for audio shots: what the microphone
// heard, kept the way screenshots keep the screen.
const audioShotSchema = `CREATE TABLE IF NOT EXISTS audio_shots (
		id      INTEGER PRIMARY KEY,
		name    TEXT NOT NULL,
		created TEXT NOT NULL,
		ms      INTEGER NOT NULL,
		rate    INTEGER NOT NULL,
		peak_db REAL NOT NULL,
		rms_db  REAL NOT NULL,
		size    INTEGER NOT NULL,
		wav     BLOB NOT NULL
	);
	DROP VIEW IF EXISTS audio_shot_list;
	CREATE VIEW audio_shot_list AS
		SELECT id, name, created, ms, rate, peak_db, rms_db, size FROM audio_shots;`

// ErrNoRow: the id names nothing.
var ErrNoRow = errors.New("settings: no such row")

// run executes one statement; bind sets its parameters, row reads each
// result (nil: none expected).
func run(db *sqlite3.Conn, sql string, bind func(*sqlite3.Stmt), row func(*sqlite3.Stmt)) error {
	st, _, err := db.Prepare(sql)
	if err != nil {
		return err
	}
	defer st.Close()
	if bind != nil {
		bind(st)
	}
	for st.Step() {
		if row != nil {
			row(st)
		}
	}
	return st.Err()
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func flag(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// Notification is one notice a program posted.
type Notification struct {
	ID      int64
	App     string
	Title   string
	Body    string
	Action  string // a shell line run when it is clicked ("": none)
	Created time.Time
	Read    bool
}

// keepNotifications is how many stay; older ones go as new ones come.
const keepNotifications = 200

// AddNotification stores n and returns its id.
func (s *Store) AddNotification(ctx context.Context, n Notification) (int64, error) {
	if strings.TrimSpace(n.Title) == "" {
		return 0, errors.New("notification: no title")
	}
	if n.App == "" {
		n.App = "godeep"
	}
	if n.Created.IsZero() {
		n.Created = time.Now()
	}
	var id int64
	err := s.tx(ctx, true, func(db *sqlite3.Conn) error {
		// The id is the time in ms, or one past the newest: never reused, also
		// after a clear, so a reader can ask what came after the last it saw.
		if err := run(db, `INSERT INTO notifications (app, title, body, action, created, read, id)
			VALUES (?, ?, ?, ?, ?, ?, max(?, (SELECT coalesce(max(id), 0) + 1 FROM notifications))) RETURNING id`,
			func(st *sqlite3.Stmt) {
				st.BindInt64(7, time.Now().UnixMilli())
				st.BindText(1, n.App)
				st.BindText(2, n.Title)
				st.BindText(3, n.Body)
				st.BindText(4, n.Action)
				st.BindText(5, stamp(n.Created))
				st.BindInt64(6, flag(n.Read))
			}, func(st *sqlite3.Stmt) { id = st.ColumnInt64(0) }); err != nil {
			return err
		}
		return run(db, `DELETE FROM notifications WHERE id NOT IN (SELECT id FROM notifications ORDER BY id DESC LIMIT ?)`,
			func(st *sqlite3.Stmt) { st.BindInt64(1, keepNotifications) }, nil)
	})
	return id, err
}

// Notifications lists the newest ones first, at most limit.
func (s *Store) Notifications(ctx context.Context, limit int) ([]Notification, error) {
	var out []Notification
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		return run(db, `SELECT id, app, title, body, action, created, read FROM notifications ORDER BY id DESC LIMIT ?`,
			func(st *sqlite3.Stmt) { st.BindInt64(1, int64(limit)) },
			func(st *sqlite3.Stmt) {
				n := Notification{ID: st.ColumnInt64(0), App: st.ColumnText(1), Title: st.ColumnText(2), Body: st.ColumnText(3),
					Action: st.ColumnText(4), Read: st.ColumnInt(6) != 0}
				n.Created, _ = time.Parse(time.RFC3339, st.ColumnText(5))
				out = append(out, n)
			})
	})
	return out, err
}

// ReadNotifications marks them all read.
func (s *Store) ReadNotifications(ctx context.Context) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return run(db, `UPDATE notifications SET read = 1 WHERE read = 0`, nil, nil)
	})
}

// ClearNotifications removes notice id, or all of them (id 0).
func (s *Store) ClearNotifications(ctx context.Context, id int64) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return run(db, `DELETE FROM notifications WHERE ? IN (0, id)`, func(st *sqlite3.Stmt) { st.BindInt64(1, id) }, nil)
	})
}

// Trashed is a file or directory in the trash: its bytes stay on their
// volume, at Stored, so trashing and restoring are renames.
type Trashed struct {
	ID      int64
	Volume  string
	Path    string // where it was, on Volume
	Stored  string // where it is now, on Volume
	Dir     bool
	Size    int64
	Trashed time.Time
}

// AddTrash records t and returns its id.
func (s *Store) AddTrash(ctx context.Context, t Trashed) (int64, error) {
	if t.Volume == "" || t.Path == "" || t.Stored == "" {
		return 0, errors.New("trash: a volume, a path and a stored path are needed")
	}
	if t.Trashed.IsZero() {
		t.Trashed = time.Now()
	}
	var id int64
	err := s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return run(db, `INSERT INTO trash (volume, path, stored, dir, size, trashed) VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
			func(st *sqlite3.Stmt) {
				st.BindText(1, t.Volume)
				st.BindText(2, t.Path)
				st.BindText(3, t.Stored)
				st.BindInt64(4, flag(t.Dir))
				st.BindInt64(5, t.Size)
				st.BindText(6, stamp(t.Trashed))
			}, func(st *sqlite3.Stmt) { id = st.ColumnInt64(0) })
	})
	return id, err
}

// Trash lists the trash, newest first.
func (s *Store) Trash(ctx context.Context) ([]Trashed, error) {
	var out []Trashed
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		return run(db, `SELECT id, volume, path, stored, dir, size, trashed FROM trash ORDER BY id DESC`, nil,
			func(st *sqlite3.Stmt) {
				t := Trashed{ID: st.ColumnInt64(0), Volume: st.ColumnText(1), Path: st.ColumnText(2), Stored: st.ColumnText(3),
					Dir: st.ColumnInt(4) != 0, Size: st.ColumnInt64(5)}
				t.Trashed, _ = time.Parse(time.RFC3339, st.ColumnText(6))
				out = append(out, t)
			})
	})
	return out, err
}

// ForgetTrash drops the record of id (the caller has moved or removed the
// bytes).
func (s *Store) ForgetTrash(ctx context.Context, id int64) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return run(db, `DELETE FROM trash WHERE id = ?`, func(st *sqlite3.Stmt) { st.BindInt64(1, id) }, nil)
	})
}

// Screenshot is a picture of the screen. List leaves PNG empty.
type Screenshot struct {
	ID            int64
	Name          string
	Created       time.Time
	Width, Height int
	Size          int64
	PNG           []byte
}

// AddScreenshot stores a picture and returns its id.
func (s *Store) AddScreenshot(ctx context.Context, p Screenshot) (int64, error) {
	if len(p.PNG) == 0 || p.Name == "" {
		return 0, errors.New("screenshot: a name and a picture are needed")
	}
	if p.Created.IsZero() {
		p.Created = time.Now()
	}
	var id int64
	err := s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return run(db, `INSERT INTO screenshots (name, created, width, height, size, png) VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
			func(st *sqlite3.Stmt) {
				st.BindText(1, p.Name)
				st.BindText(2, stamp(p.Created))
				st.BindInt64(3, int64(p.Width))
				st.BindInt64(4, int64(p.Height))
				st.BindInt64(5, int64(len(p.PNG)))
				st.BindBlob(6, p.PNG)
			}, func(st *sqlite3.Stmt) { id = st.ColumnInt64(0) })
	})
	return id, err
}

// Screenshots lists them, newest first, without their pictures.
func (s *Store) Screenshots(ctx context.Context) ([]Screenshot, error) {
	var out []Screenshot
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		return run(db, `SELECT id, name, created, width, height, size FROM screenshots ORDER BY id DESC`, nil,
			func(st *sqlite3.Stmt) { out = append(out, shotRow(st)) })
	})
	return out, err
}

func shotRow(st *sqlite3.Stmt) Screenshot {
	p := Screenshot{ID: st.ColumnInt64(0), Name: st.ColumnText(1), Width: st.ColumnInt(3), Height: st.ColumnInt(4), Size: st.ColumnInt64(5)}
	p.Created, _ = time.Parse(time.RFC3339, st.ColumnText(2))
	return p
}

// Screenshot is one with its picture (id 0: the newest).
func (s *Store) Screenshot(ctx context.Context, id int64) (Screenshot, error) {
	var p Screenshot
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		return run(db, `SELECT id, name, created, width, height, size, png FROM screenshots WHERE ? IN (0, id) ORDER BY id DESC LIMIT 1`,
			func(st *sqlite3.Stmt) { st.BindInt64(1, id) },
			func(st *sqlite3.Stmt) {
				p = shotRow(st)
				p.PNG = append([]byte(nil), st.ColumnRawBlob(6)...)
			})
	})
	if err == nil && p.ID == 0 {
		err = ErrNoRow
	}
	return p, err
}

// DeleteScreenshot removes one.
func (s *Store) DeleteScreenshot(ctx context.Context, id int64) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return run(db, `DELETE FROM screenshots WHERE id = ?`, func(st *sqlite3.Stmt) { st.BindInt64(1, id) }, nil)
	})
}

// AudioShot is a recording kept in the database, a WAV file. Levels are dB
// below full scale.
type AudioShot struct {
	ID            int64
	Name          string
	Created       time.Time
	Length        time.Duration
	Rate          int
	PeakDB, RMSDB float64
	Size          int64
	WAV           []byte
}

// AddAudioShot stores a recording and returns its id.
func (s *Store) AddAudioShot(ctx context.Context, a AudioShot) (int64, error) {
	if len(a.WAV) == 0 || a.Name == "" {
		return 0, errors.New("audio shot: a name and a recording are needed")
	}
	if a.Created.IsZero() {
		a.Created = time.Now()
	}
	var id int64
	err := s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return run(db, `INSERT INTO audio_shots (name, created, ms, rate, peak_db, rms_db, size, wav) VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			func(st *sqlite3.Stmt) {
				st.BindText(1, a.Name)
				st.BindText(2, stamp(a.Created))
				st.BindInt64(3, a.Length.Milliseconds())
				st.BindInt64(4, int64(a.Rate))
				st.BindFloat(5, a.PeakDB)
				st.BindFloat(6, a.RMSDB)
				st.BindInt64(7, int64(len(a.WAV)))
				st.BindBlob(8, a.WAV)
			}, func(st *sqlite3.Stmt) { id = st.ColumnInt64(0) })
	})
	return id, err
}

const audioShotColumns = `id, name, created, ms, rate, peak_db, rms_db, size`

func audioShotRow(st *sqlite3.Stmt) AudioShot {
	a := AudioShot{ID: st.ColumnInt64(0), Name: st.ColumnText(1), Length: time.Duration(st.ColumnInt64(3)) * time.Millisecond,
		Rate: st.ColumnInt(4), PeakDB: st.ColumnFloat(5), RMSDB: st.ColumnFloat(6), Size: st.ColumnInt64(7)}
	a.Created, _ = time.Parse(time.RFC3339, st.ColumnText(2))
	return a
}

// AudioShots lists them, newest first, without their sound.
func (s *Store) AudioShots(ctx context.Context) ([]AudioShot, error) {
	var out []AudioShot
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		return run(db, `SELECT `+audioShotColumns+` FROM audio_shots ORDER BY id DESC`, nil,
			func(st *sqlite3.Stmt) { out = append(out, audioShotRow(st)) })
	})
	return out, err
}

// AudioShot is one with its sound (id 0: the newest).
func (s *Store) AudioShot(ctx context.Context, id int64) (AudioShot, error) {
	var a AudioShot
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		return run(db, `SELECT `+audioShotColumns+`, wav FROM audio_shots WHERE ? IN (0, id) ORDER BY id DESC LIMIT 1`,
			func(st *sqlite3.Stmt) { st.BindInt64(1, id) },
			func(st *sqlite3.Stmt) {
				a = audioShotRow(st)
				a.WAV = append([]byte(nil), st.ColumnRawBlob(8)...)
			})
	})
	if err == nil && a.ID == 0 {
		err = ErrNoRow
	}
	return a, err
}

// DeleteAudioShot removes one.
func (s *Store) DeleteAudioShot(ctx context.Context, id int64) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return run(db, `DELETE FROM audio_shots WHERE id = ?`, func(st *sqlite3.Stmt) { st.BindInt64(1, id) }, nil)
	})
}

// IndexedFile is a file or directory the search index knows.
type IndexedFile struct {
	Volume, Path string
	Dir          bool
	Size         int64
	Modified     time.Time
}

// IndexFiles adds or refreshes files seen by scan number scan.
func (s *Store) IndexFiles(ctx context.Context, scan int64, files []IndexedFile) error {
	if len(files) == 0 {
		return nil
	}
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`INSERT INTO file_index (volume, path, name, dir, size, modified, scan) VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (volume, path) DO UPDATE SET dir = excluded.dir, size = excluded.size, modified = excluded.modified, scan = excluded.scan`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, f := range files {
			st.BindText(1, f.Volume)
			st.BindText(2, f.Path)
			st.BindText(3, f.Path[strings.LastIndexByte(f.Path, '/')+1:])
			st.BindInt64(4, flag(f.Dir))
			st.BindInt64(5, f.Size)
			st.BindText(6, stamp(f.Modified))
			st.BindInt64(7, scan)
			for st.Step() {
			}
			if err := st.Reset(); err != nil {
				return err
			}
		}
		return nil
	})
}

// IndexScan is the number of volume's last scan (0: never scanned).
func (s *Store) IndexScan(ctx context.Context, volume string) (int64, error) {
	var n int64
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		return run(db, `SELECT coalesce(max(scan), 0) FROM file_index WHERE volume = ?`,
			func(st *sqlite3.Stmt) { st.BindText(1, volume) }, func(st *sqlite3.Stmt) { n = st.ColumnInt64(0) })
	})
	return n, err
}

// IndexDone drops the files of volume that scan didn't see.
func (s *Store) IndexDone(ctx context.Context, volume string, scan int64) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return run(db, `DELETE FROM file_index WHERE volume = ? AND scan < ?`, func(st *sqlite3.Stmt) {
			st.BindText(1, volume)
			st.BindInt64(2, scan)
		}, nil)
	})
}

// likeEscape makes s literal in a LIKE pattern with ESCAPE '\'.
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// SearchFiles finds files whose name holds every word of query: the exact
// name first, then names that start with the first word, then the shortest
// paths.
func (s *Store) SearchFiles(ctx context.Context, query string, limit int) ([]IndexedFile, error) {
	words := strings.Fields(query)
	if len(words) == 0 {
		return nil, nil
	}
	var sql strings.Builder
	sql.WriteString(`SELECT volume, path, dir, size, modified FROM file_index WHERE 1`)
	for range words {
		sql.WriteString(` AND name LIKE '%' || ? || '%' ESCAPE '\'`)
	}
	sql.WriteString(` ORDER BY name LIKE ? ESCAPE '\' DESC, name LIKE ? || '%' ESCAPE '\' DESC, length(path), path LIMIT ?`)
	var out []IndexedFile
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		return run(db, sql.String(), func(st *sqlite3.Stmt) {
			for i, w := range words {
				st.BindText(i+1, likeEscape(w))
			}
			n := len(words)
			st.BindText(n+1, likeEscape(strings.Join(words, " ")))
			st.BindText(n+2, likeEscape(words[0]))
			st.BindInt64(n+3, int64(limit))
		}, func(st *sqlite3.Stmt) {
			f := IndexedFile{Volume: st.ColumnText(0), Path: st.ColumnText(1), Dir: st.ColumnInt(2) != 0, Size: st.ColumnInt64(3)}
			f.Modified, _ = time.Parse(time.RFC3339, st.ColumnText(4))
			out = append(out, f)
		})
	})
	return out, err
}
