package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// Fonts is one namespace of the fonts table: font files (TrueType or
// OpenType) a style keeps, one per style of the family: regular, bold.
type Fonts struct {
	s  *Store
	ns string
}

// Fonts is namespace ns of the fonts table (a style's name).
func (s *Store) Fonts(ns string) Fonts { return Fonts{s, ns} }

// Font is one stored font file.
type Font struct {
	Style   string // regular, bold
	Family  string // JetBrainsMono Nerd Font
	Data    []byte // the file; nil from List
	Size    int64
	Meta    json.RawMessage
	Updated time.Time
}

// Put stores f under f.Style, replacing what was there.
func (fs Fonts) Put(ctx context.Context, f Font) error {
	if fs.ns == "" || f.Style == "" || len(f.Data) == 0 {
		return errors.New("settings: fonts: empty namespace, style or data")
	}
	meta := f.Meta
	if len(meta) == 0 {
		meta = json.RawMessage("{}")
	}
	return fs.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`INSERT OR REPLACE INTO fonts (ns, style, family, data, size, meta, updated) VALUES (?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, fs.ns)
		st.BindText(2, f.Style)
		st.BindText(3, f.Family)
		st.BindBlob(4, f.Data)
		st.BindInt64(5, int64(len(f.Data)))
		st.BindText(6, string(meta))
		st.BindText(7, time.Now().UTC().Format(time.RFC3339Nano))
		if err := st.Exec(); err != nil {
			return fmt.Errorf("settings: font %s/%s: %w", fs.ns, f.Style, err)
		}
		return nil
	})
}

func scanFont(st *sqlite3.Stmt) Font {
	f := Font{Style: st.ColumnText(0), Family: st.ColumnText(1), Size: st.ColumnInt64(2), Meta: json.RawMessage(st.ColumnText(3))}
	f.Updated, _ = time.Parse(time.RFC3339Nano, st.ColumnText(4))
	return f
}

// Get returns the font for style, with its data; false if there is none.
func (fs Fonts) Get(ctx context.Context, style string) (Font, bool, error) {
	var f Font
	found := false
	err := fs.s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT style, family, size, meta, updated, data FROM fonts WHERE ns = ? AND style = ?`)
		if err != nil {
			if noTable(err) {
				return nil // a database from before migration 13
			}
			return err
		}
		defer st.Close()
		st.BindText(1, fs.ns)
		st.BindText(2, style)
		if st.Step() {
			found = true
			f = scanFont(st)
			f.Data = append([]byte{}, st.ColumnRawBlob(5)...)
		}
		return st.Err()
	})
	return f, found, err
}

// List returns the namespace's fonts by style, without their data.
func (fs Fonts) List(ctx context.Context) ([]Font, error) {
	var out []Font
	err := fs.s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT style, family, size, meta, updated FROM fonts WHERE ns = ? ORDER BY style`)
		if err != nil {
			if noTable(err) {
				return nil
			}
			return err
		}
		defer st.Close()
		st.BindText(1, fs.ns)
		for st.Step() {
			out = append(out, scanFont(st))
		}
		return st.Err()
	})
	return out, err
}

// Clear empties the namespace.
func (fs Fonts) Clear(ctx context.Context) error {
	return fs.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return exec(db, `DELETE FROM fonts WHERE ns = ?`, fs.ns)
	})
}

// FontNamespaces returns every font namespace in the database, most recently
// updated first.
func (s *Store) FontNamespaces(ctx context.Context) ([]string, error) {
	var out []string
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT ns FROM fonts GROUP BY ns ORDER BY MAX(updated) DESC`)
		if err != nil {
			if noTable(err) {
				return nil
			}
			return err
		}
		defer st.Close()
		for st.Step() {
			out = append(out, st.ColumnText(0))
		}
		return st.Err()
	})
	return out, err
}
