package settings

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// WasmApp is one WASI program kept in godeep.db (table wasm_app, view
// wasm_apps). apps/wasm loads Wasm and runs it with wazero. List and the
// view omit the bytes; Size is set either way.
type WasmApp struct {
	Name    string
	Usage   string
	Wasm    []byte
	Size    int64
	Updated time.Time
}

// WasmApps lists every stored program, without its module bytes.
func (s *Store) WasmApps(ctx context.Context) ([]WasmApp, error) {
	var out []WasmApp
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT name, usage, length(wasm), updated FROM wasm_app ORDER BY name`)
		if err != nil {
			if noTable(err) {
				return nil
			}
			return err
		}
		defer st.Close()
		for st.Step() {
			app := WasmApp{
				Name:  st.ColumnText(0),
				Usage: st.ColumnText(1),
				Size:  st.ColumnInt64(2),
			}
			app.Updated, _ = time.Parse(time.RFC3339Nano, st.ColumnText(3))
			out = append(out, app)
		}
		return st.Err()
	})
	return out, err
}

// WasmApp returns the program name, including its module. ok is false when
// there is no such row.
func (s *Store) WasmApp(ctx context.Context, name string) (WasmApp, bool, error) {
	var app WasmApp
	found := false
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT name, usage, wasm, updated FROM wasm_app WHERE name = ?`)
		if err != nil {
			if noTable(err) {
				return nil
			}
			return err
		}
		defer st.Close()
		st.BindText(1, name)
		if st.Step() {
			found = true
			app = WasmApp{
				Name:  st.ColumnText(0),
				Usage: st.ColumnText(1),
				Wasm:  append([]byte{}, st.ColumnRawBlob(2)...),
			}
			app.Size = int64(len(app.Wasm))
			app.Updated, _ = time.Parse(time.RFC3339Nano, st.ColumnText(3))
		}
		return st.Err()
	})
	return app, found, err
}

// PutWasmApp stores app, replacing a row with the same name.
func (s *Store) PutWasmApp(ctx context.Context, app WasmApp) error {
	if !validWasmName(app.Name) {
		return fmt.Errorf("settings: wasm app: bad name %q", app.Name)
	}
	if len(app.Wasm) < 4 || string(app.Wasm[:4]) != "\x00asm" {
		return errors.New("settings: wasm app: not a wasm module")
	}
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`INSERT OR REPLACE INTO wasm_app (name, usage, wasm, updated) VALUES (?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, app.Name)
		st.BindText(2, app.Usage)
		st.BindBlob(3, app.Wasm)
		st.BindText(4, time.Now().UTC().Format(time.RFC3339Nano))
		if err := st.Exec(); err != nil {
			return fmt.Errorf("settings: wasm app %s: %w", app.Name, err)
		}
		return nil
	})
}

// HasWasmApp reports whether name is stored, without reading the module.
func (s *Store) HasWasmApp(ctx context.Context, name string) (bool, error) {
	found := false
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT 1 FROM wasm_app WHERE name = ?`)
		if err != nil {
			if noTable(err) {
				return nil
			}
			return err
		}
		defer st.Close()
		st.BindText(1, name)
		if st.Step() {
			found = true
		}
		return st.Err()
	})
	return found, err
}

// DeleteWasmApp removes name. A missing row is not an error.
func (s *Store) DeleteWasmApp(ctx context.Context, name string) error {
	if name == "" {
		return errors.New("settings: wasm app: empty name")
	}
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`DELETE FROM wasm_app WHERE name = ?`)
		if err != nil {
			if noTable(err) {
				return nil
			}
			return err
		}
		defer st.Close()
		st.BindText(1, name)
		return st.Exec()
	})
}

func validWasmName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == '.':
		default:
			return false
		}
	}
	return true
}
