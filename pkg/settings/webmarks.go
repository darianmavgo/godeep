package settings

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// webMarksSchema is the migration with the folders of bookmarks and their order.
// web_bookmarks still says which pages have a bookmark, for older builds too: a
// row here whose url isn't there was deleted by one, and a page there that isn't
// here was added by one.
const webMarksSchema = `
CREATE TABLE IF NOT EXISTS web_bookmark_nodes (
	id       INTEGER PRIMARY KEY, -- from 3 on
	parent   INTEGER NOT NULL,    -- 1 is the bookmarks bar, 2 "Other bookmarks"
	position INTEGER NOT NULL,
	title    TEXT NOT NULL,
	url      TEXT,                -- NULL for a folder
	created  INTEGER NOT NULL
);
`

// The folders that are always there, by Chromium's ids.
const (
	BookmarksBar   = 1
	OtherBookmarks = 2
)

// WebBookmarkNode is a bookmark, or a folder if it has no URL.
type WebBookmarkNode struct {
	ID         int64 // 0 for a new one
	Title, URL string
	Created    int64
	Children   []*WebBookmarkNode
}

// Find is the node with id below n, the folder it is in and its place there.
func (n *WebBookmarkNode) Find(id int64) (found, in *WebBookmarkNode, at int) {
	for i, c := range n.Children {
		if c.ID == id {
			return c, n, i
		}
		if f, p, j := c.Find(id); f != nil {
			return f, p, j
		}
	}
	return nil, nil, 0
}

// Marks are the bookmarks below n, in order.
func (n *WebBookmarkNode) Marks() (out []*WebBookmarkNode) {
	for _, c := range n.Children {
		if c.URL != "" {
			out = append(out, c)
		}
		out = append(out, c.Marks()...)
	}
	return out
}

func newBookmarkRoot() *WebBookmarkNode {
	return &WebBookmarkNode{Children: []*WebBookmarkNode{{ID: BookmarksBar, Title: "Bookmarks bar"}, {ID: OtherBookmarks, Title: "Other bookmarks"}}}
}

// WebBookmarkTree is the bookmarks bar and the other bookmarks, with all that is
// in them.
func (s *Store) WebBookmarkTree(ctx context.Context) (*WebBookmarkNode, error) {
	var root *WebBookmarkNode
	var strays bool
	err := s.read(ctx, func(db *sqlite3.Conn) (err error) {
		root, strays, err = readBookmarks(db)
		return err
	})
	switch {
	case errors.Is(err, errNoDB) || noTable(err) || err == nil && root == nil:
		return newBookmarkRoot(), nil
	case err != nil || !strays:
		return root, err
	}
	return s.WebBookmarkEdit(ctx, func(*WebBookmarkNode) error { return nil }) // which gives them ids
}

// WebBookmarkEdit has edit change the tree, keeps it and returns it as it is
// then. Nothing changes if edit fails.
func (s *Store) WebBookmarkEdit(ctx context.Context, edit func(root *WebBookmarkNode) error) (*WebBookmarkNode, error) {
	var root *WebBookmarkNode
	err := s.tx(ctx, true, func(db *sqlite3.Conn) (err error) {
		if root, _, err = readBookmarks(db); err != nil {
			return err
		}
		if err = edit(root); err != nil {
			return err
		}
		return writeBookmarks(db, root, time.Now().Unix())
	})
	return root, err
}

// readBookmarks also reports whether there are bookmarks without an id.
func readBookmarks(db *sqlite3.Conn) (root *WebBookmarkNode, strays bool, err error) {
	root = newBookmarkRoot()
	marks := map[string]*WebBookmarkNode{} // of web_bookmarks, until they have their place
	var order []*WebBookmarkNode
	if err := eachRow(db, `SELECT url, title, created FROM web_bookmarks ORDER BY created, url`, func(st *sqlite3.Stmt) {
		m := &WebBookmarkNode{URL: st.ColumnText(0), Title: st.ColumnText(1), Created: st.ColumnInt64(2)}
		marks[m.URL] = m
		order = append(order, m)
	}); err != nil {
		return nil, false, err
	}
	type row struct {
		*WebBookmarkNode
		parent int64
	}
	var rows []row
	folders := map[int64]*WebBookmarkNode{BookmarksBar: root.Children[0], OtherBookmarks: root.Children[1]}
	parents := map[int64]int64{}
	if err := eachRow(db, `SELECT id, parent, title, coalesce(url, ''), created FROM web_bookmark_nodes ORDER BY position, id`, func(st *sqlite3.Stmt) {
		r := row{&WebBookmarkNode{ID: st.ColumnInt64(0), Title: st.ColumnText(2), URL: st.ColumnText(3), Created: st.ColumnInt64(4)}, st.ColumnInt64(1)}
		if r.ID <= OtherBookmarks {
			return
		}
		if r.URL == "" {
			folders[r.ID], parents[r.ID] = r.WebBookmarkNode, r.parent
		}
		rows = append(rows, r)
	}); err != nil {
		return nil, false, err
	}
	placed := map[string]bool{}
	for _, r := range rows {
		if r.URL != "" {
			m := marks[r.URL]
			if m == nil {
				continue
			}
			if !placed[r.URL] { // the title there is the first one's
				r.Title = m.Title
			}
			placed[r.URL] = true
		}
		// A folder that is lost, or in itself, is one of the bar.
		up := r.parent
		for n := 0; up > OtherBookmarks && up != r.ID && n <= len(folders); n++ {
			up = parents[up]
		}
		in := folders[r.parent]
		if in == nil || up == r.ID {
			in = folders[BookmarksBar]
		}
		in.Children = append(in.Children, r.WebBookmarkNode)
	}
	for _, m := range order {
		if !placed[m.URL] {
			strays = true
			folders[BookmarksBar].Children = append(folders[BookmarksBar].Children, m)
		}
	}
	return root, strays, nil
}

func writeBookmarks(db *sqlite3.Conn, root *WebBookmarkNode, now int64) error {
	next := int64(OtherBookmarks)
	var highest func(n *WebBookmarkNode)
	highest = func(n *WebBookmarkNode) {
		next = max(next, n.ID)
		for _, c := range n.Children {
			highest(c)
		}
	}
	highest(root)
	if err := execWith(db, `DELETE FROM web_bookmark_nodes`); err != nil {
		return err
	}
	keep := map[string]bool{}
	var put func(n *WebBookmarkNode) error
	put = func(n *WebBookmarkNode) error {
		for i, c := range n.Children {
			c.Title, c.URL = strings.TrimSpace(c.Title), strings.TrimSpace(c.URL)
			if c.ID == 0 {
				next++
				c.ID = next
			}
			if c.Created == 0 {
				c.Created = now
			}
			if c.URL == "" {
				if err := execWith(db, `INSERT INTO web_bookmark_nodes(id, parent, position, title, url, created) VALUES(?, ?, ?, ?, NULL, ?)`, c.ID, n.ID, int64(i), c.Title, c.Created); err != nil {
					return err
				}
				if err := put(c); err != nil {
					return err
				}
				continue
			}
			if err := execWith(db, `INSERT INTO web_bookmark_nodes(id, parent, position, title, url, created) VALUES(?, ?, ?, ?, ?, ?)`, c.ID, n.ID, int64(i), c.Title, c.URL, c.Created); err != nil {
				return err
			}
			keep[c.URL] = true
		}
		return nil
	}
	for _, f := range root.Children {
		if err := put(f); err != nil {
			return err
		}
	}
	// web_bookmarks, whose title is that of the first in the order they are read.
	var gone []string
	if err := eachRow(db, `SELECT url FROM web_bookmarks`, func(st *sqlite3.Stmt) {
		if u := st.ColumnText(0); !keep[u] {
			gone = append(gone, u)
		}
	}); err != nil {
		return err
	}
	for _, u := range gone {
		if err := exec(db, `DELETE FROM web_bookmarks WHERE url = ?`, u); err != nil {
			return err
		}
	}
	return execWith(db, `INSERT INTO web_bookmarks(url, title, created)
		SELECT url, title, created FROM (SELECT *, row_number() OVER (PARTITION BY url ORDER BY position, id) AS n FROM web_bookmark_nodes WHERE url IS NOT NULL) WHERE n = 1
		ON CONFLICT(url) DO UPDATE SET title = excluded.title`)
}

// SortByName puts what is in the folder in Chromium's order: folders first, then
// by title.
func (n *WebBookmarkNode) SortByName() {
	slices.SortStableFunc(n.Children, func(a, b *WebBookmarkNode) int {
		if (a.URL == "") != (b.URL == "") {
			if a.URL == "" {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
	})
}
