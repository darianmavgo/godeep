package settings

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/ncruces/go-sqlite3"

	"godeep/pkg/gdl"
)

// UI documents (pkg/gdl): ui_doc, ui_node, ui_bind and ui_action (schema 8).
// A document is read and written whole, in one transaction, so a reader
// never sees half of a save. Every load goes through gdl's checks, so rows
// someone edited with SQL are held to the same rules as a .gdl file.

// Where a document came from (ui_doc.source).
const (
	UIBuiltin = "builtin" // seeded from the image; SeedUIDoc may refresh it
	UIUser    = "user"    // written by someone; SeedUIDoc leaves it alone
)

// UIDocInfo is one ui_doc row.
type UIDocInfo struct {
	Name, Source string
	Updated      time.Time
	Nodes        int
}

// UIDocs lists the documents.
func (s *Store) UIDocs(ctx context.Context) ([]UIDocInfo, error) {
	var out []UIDocInfo
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT d.name, d.source, d.updated,
			(SELECT count(*) FROM ui_node n WHERE n.doc = d.name) FROM ui_doc d ORDER BY d.name`)
		if err != nil {
			return err
		}
		defer st.Close()
		for st.Step() {
			d := UIDocInfo{Name: st.ColumnText(0), Source: st.ColumnText(1), Nodes: st.ColumnInt(3)}
			d.Updated, _ = time.Parse(time.RFC3339, st.ColumnText(2))
			out = append(out, d)
		}
		return st.Err()
	})
	return out, err
}

// UIRows reads document name's rows as stored (unchecked); found is false
// when there is no such document.
func (s *Store) UIRows(ctx context.Context, name string) (r gdl.Rows, found bool, err error) {
	err = s.read(ctx, func(db *sqlite3.Conn) error {
		var e error
		r, found, e = uiRows(db, name)
		return e
	})
	return r, found, err
}

// UIDoc loads and checks document name.
func (s *Store) UIDoc(ctx context.Context, name string) (*gdl.Doc, error) {
	r, found, err := s.UIRows(ctx, name)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("settings: no UI document %q", name)
	}
	return gdl.FromRows(name, r)
}

func uiRows(db *sqlite3.Conn, name string) (gdl.Rows, bool, error) {
	var r gdl.Rows
	found := false
	q := func(sql string, row func(st *sqlite3.Stmt)) error {
		st, _, err := db.Prepare(sql)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, name)
		for st.Step() {
			row(st)
		}
		return st.Err()
	}
	if err := q(`SELECT 1 FROM ui_doc WHERE name = ?`, func(*sqlite3.Stmt) { found = true }); err != nil {
		return r, false, err
	}
	if err := q(`SELECT id, parent, ord, kind, props FROM ui_node WHERE doc = ? ORDER BY parent, ord, id`, func(st *sqlite3.Stmt) {
		r.Nodes = append(r.Nodes, gdl.NodeRow{Doc: name, ID: st.ColumnText(0), Parent: st.ColumnText(1), Ord: st.ColumnInt(2), Kind: st.ColumnText(3), Props: st.ColumnText(4)})
	}); err != nil {
		return r, false, err
	}
	if err := q(`SELECT node, source FROM ui_bind WHERE doc = ? ORDER BY node`, func(st *sqlite3.Stmt) {
		r.Binds = append(r.Binds, gdl.BindRow{Doc: name, Node: st.ColumnText(0), Source: st.ColumnText(1)})
	}); err != nil {
		return r, false, err
	}
	if err := q(`SELECT node, event, run FROM ui_action WHERE doc = ? ORDER BY node, event`, func(st *sqlite3.Stmt) {
		r.Actions = append(r.Actions, gdl.ActionRow{Doc: name, Node: st.ColumnText(0), Event: st.ColumnText(1), Run: st.ColumnText(2)})
	}); err != nil {
		return r, false, err
	}
	return r, found, nil
}

// SaveUIDoc replaces document d.Name with d, marked as the user's.
func (s *Store) SaveUIDoc(ctx context.Context, d *gdl.Doc) error {
	return s.saveUI(ctx, d, UIUser)
}

// SeedUIDoc writes a built-in document: when it is missing, or still the
// built-in one (an older image's version). A document someone saved is
// left as it is; it reports whether it wrote.
func (s *Store) SeedUIDoc(ctx context.Context, d *gdl.Doc) (bool, error) {
	wrote := false
	err := s.tx(ctx, true, func(db *sqlite3.Conn) error {
		src := ""
		st, _, err := db.Prepare(`SELECT source FROM ui_doc WHERE name = ?`)
		if err != nil {
			return err
		}
		st.BindText(1, d.Name)
		if st.Step() {
			src = st.ColumnText(0)
		}
		err = st.Err()
		st.Close()
		if err != nil || src == UIUser {
			return err
		}
		if src == UIBuiltin {
			if cur, _, err := uiRows(db, d.Name); err == nil {
				if old, err := gdl.FromRows(d.Name, cur); err == nil && gdl.Format(old) == gdl.Format(d) {
					return nil // already this version
				}
			}
		}
		wrote = true
		return writeUI(db, d, UIBuiltin)
	})
	return wrote, err
}

// DeleteUIDoc removes document name.
func (s *Store) DeleteUIDoc(ctx context.Context, name string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error { return deleteUI(db, name) })
}

func (s *Store) saveUI(ctx context.Context, d *gdl.Doc, source string) error {
	if err := d.Check(); err != nil {
		return err
	}
	return s.tx(ctx, true, func(db *sqlite3.Conn) error { return writeUI(db, d, source) })
}

func deleteUI(db *sqlite3.Conn, name string) error {
	for _, t := range []string{`DELETE FROM ui_node WHERE doc = ?`, `DELETE FROM ui_bind WHERE doc = ?`, `DELETE FROM ui_action WHERE doc = ?`, `DELETE FROM ui_doc WHERE name = ?`} {
		if err := exec(db, t, name); err != nil {
			return err
		}
	}
	return nil
}

func writeUI(db *sqlite3.Conn, d *gdl.Doc, source string) error {
	if err := deleteUI(db, d.Name); err != nil {
		return err
	}
	r := gdl.ToRows(d)
	if err := exec(db, `INSERT INTO ui_doc (name, source, updated) VALUES (?, ?, ?)`, d.Name, source, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	for _, n := range r.Nodes {
		if err := exec(db, `INSERT INTO ui_node (doc, id, parent, ord, kind, props) VALUES (?, ?, ?, ?, ?, ?)`, n.Doc, n.ID, n.Parent, strconv.Itoa(n.Ord), n.Kind, n.Props); err != nil {
			return err
		}
	}
	for _, b := range r.Binds {
		if err := exec(db, `INSERT INTO ui_bind (doc, node, source) VALUES (?, ?, ?)`, b.Doc, b.Node, b.Source); err != nil {
			return err
		}
	}
	for _, a := range r.Actions {
		if err := exec(db, `INSERT INTO ui_action (doc, node, event, run) VALUES (?, ?, ?, ?)`, a.Doc, a.Node, a.Event, a.Run); err != nil {
			return err
		}
	}
	return nil
}
