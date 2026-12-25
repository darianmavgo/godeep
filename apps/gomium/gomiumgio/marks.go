package gomiumgio

import (
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"html/template"
	"image"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/layout"

	"godeep/pkg/settings"
	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// The folders of bookmarks, and chrome://bookmarks, as Chromium 162 draws it.

const (
	marksDo  = BookmarksURL + "/" // and what
	undoMost = 20
)

var (
	//go:embed ntp/bookmarks.html
	bookmarksHTML     string
	bookmarksTemplate = template.Must(template.New("bookmarks").Parse(bookmarksHTML))

	errNoMark = errors.New("it is no longer there")
)

// marking is what the windows of a browser have together of the bookmarks.
type marking struct {
	changes atomic.Int64
	mu      sync.Mutex
	undo    []*settings.WebBookmarkNode // how they were before each change
}

// syncMarks reads the bookmarks again if any window has changed them.
func (w *Window) syncMarks() {
	n := w.profile.marks.changes.Load()
	if n == w.marksSeen {
		return
	}
	w.marksSeen = n
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	w.readMarks(ctx)
	for _, t := range w.tabs {
		if isBookmarks(t.currentURL()) {
			t.reload()
		}
	}
}

func (w *Window) readMarks(ctx context.Context) {
	st := w.opt.Store
	if st == nil {
		return
	}
	root, err := st.WebBookmarkTree(ctx)
	if err != nil && root == nil {
		return
	}
	w.markRoot = root
	bms, err := st.WebBookmarks(ctx)
	if err != nil {
		return
	}
	w.bookmarks = bms
	clear(w.bookmarkSet)
	for _, b := range bms {
		w.bookmarkSet[b.URL] = true
	}
}

// editMarks changes the bookmarks in all windows.
func (w *Window) editMarks(edit func(root *settings.WebBookmarkNode) error) error {
	if w.opt.Store == nil {
		return errors.New("nothing is kept")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m := &w.profile.marks
	m.mu.Lock()
	defer m.mu.Unlock()
	var before *settings.WebBookmarkNode
	if _, err := w.opt.Store.WebBookmarkEdit(ctx, func(root *settings.WebBookmarkNode) error {
		before = copyMarks(root, true)
		return edit(root)
	}); err != nil {
		return err
	}
	if m.undo = append(m.undo, before); len(m.undo) > undoMost {
		m.undo = m.undo[1:]
	}
	m.changes.Add(1)
	return nil
}

// undoMarks takes back the last change.
func (w *Window) undoMarks() error {
	m := &w.profile.marks
	m.mu.Lock()
	var was *settings.WebBookmarkNode
	if n := len(m.undo); n > 0 {
		was, m.undo = m.undo[n-1], m.undo[:n-1]
	}
	m.mu.Unlock()
	if was == nil {
		return nil
	}
	if err := w.editMarks(func(root *settings.WebBookmarkNode) error { root.Children = was.Children; return nil }); err != nil {
		return err
	}
	m.mu.Lock() // to take back is no change to take back
	m.undo = m.undo[:max(0, len(m.undo)-1)]
	m.mu.Unlock()
	return nil
}

// copyMarks is n with all that is in it, with the same ids or as new ones.
func copyMarks(n *settings.WebBookmarkNode, same bool) *settings.WebBookmarkNode {
	c := *n
	if !same {
		c.ID, c.Created = 0, 0
	}
	c.Children = nil
	for _, k := range n.Children {
		c.Children = append(c.Children, copyMarks(k, same))
	}
	return &c
}

// barNodes are what the bookmarks bar has.
func (w *Window) barNodes() []*settings.WebBookmarkNode {
	if w.markRoot != nil {
		return w.markRoot.Children[0].Children
	}
	var out []*settings.WebBookmarkNode
	for i, b := range slices.Backward(w.bookmarks) {
		out = append(out, &settings.WebBookmarkNode{ID: int64(settings.OtherBookmarks + len(w.bookmarks) - i), URL: b.URL, Title: b.Title, Created: b.Created})
	}
	return out
}

// marksMenu shows nodes; a folder in it opens in its place.
func (w *Tab) marksMenu(nodes []*settings.WebBookmarkNode, at image.Point) {
	var items []menuItem
	for _, m := range nodes {
		it := menuItem{label: strings.ReplaceAll(shortened(m.Title, 40), "&", "&&"), own: true}
		if m.URL == "" {
			it.label += "  ›"
			it.act = func(layout.Context) { w.marksMenu(m.Children, at) }
		} else {
			it.act = func(layout.Context) { w.navigate(m.URL, true) }
		}
		items = append(items, it)
	}
	if len(items) == 0 {
		items = []menuItem{{label: "(empty)", off: true}}
	}
	w.win.menu.show(at, 0, items)
}

// isBookmarks reports whether at is chrome://bookmarks, maybe with a folder.
func isBookmarks(at string) bool {
	if at = builtInURL(at); at == BookmarksURL {
		return true
	}
	u, err := url.Parse(at)
	return err == nil && u.Scheme == "chrome" && u.Host == "bookmarks" && strings.Trim(u.Path, "/") == ""
}

// markJSON is a node for the page's script.
type markJSON struct {
	ID       int64      `json:"id"`
	Title    string     `json:"t"`
	URL      string     `json:"u,omitempty"`
	Icon     string     `json:"i,omitempty"`
	Children []markJSON `json:"c,omitempty"`
}

func bookmarksPageHTML(root *settings.WebBookmarkNode, icon func(string) string, light bool) string {
	d := struct {
		C     settingsColors
		Icons []template.URL
		Root  markJSON
	}{C: settingsPalette(light)}
	globe := "data:image/png;base64," + base64.StdEncoding.EncodeToString(map[bool][]byte{true: globePNG, false: globeDarkPNG}[light])
	icons := map[string]string{}
	var add func(n *settings.WebBookmarkNode) markJSON
	add = func(n *settings.WebBookmarkNode) markJSON {
		m := markJSON{ID: n.ID, Title: n.Title, URL: n.URL}
		if n.URL != "" {
			data := icon(n.URL)
			if data == "" {
				data = globe
			}
			if icons[data] == "" {
				icons[data] = "i" + strconv.Itoa(len(d.Icons))
				d.Icons = append(d.Icons, template.URL(data)) // of our own making: data:TYPE;base64,
			}
			m.Icon = icons[data]
		}
		for _, c := range n.Children {
			m.Children = append(m.Children, add(c))
		}
		return m
	}
	d.Root = add(root)
	var b strings.Builder
	if err := bookmarksTemplate.Execute(&b, d); err != nil {
		return "<!doctype html><title>Bookmarks</title><p>" + template.HTMLEscapeString(err.Error())
	}
	return b.String()
}

func loadBookmarksPage(ctx context.Context, st *settings.Store, light bool) (string, error) {
	root, err := st.WebBookmarkTree(ctx)
	if err != nil && root == nil {
		return "", err
	}
	ic := content.NewIcons(st)
	return bookmarksPageHTML(root, func(page string) string { return ic.DataOf(ctx, page) }, light), nil
}

// marksDoes does what a control of chrome://bookmarks asks for.
func (w *Tab) marksDoes(what string, q url.Values) {
	num := func(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
	var ids []int64
	for _, s := range q["id"] {
		if n := num(s); n > settings.OtherBookmarks && !slices.Contains(ids, n) {
			ids = append(ids, n)
		}
	}
	title, at := strings.TrimSpace(q.Get("title")), strings.TrimSpace(q.Get("url"))
	if at != "" && fetch.SchemeOf(at) == "" {
		return
	}
	var err error
	switch what {
	case "open":
		w.openMarks(ids, q.Get("how"))
	case "undo":
		err = w.win.undoMarks()
	case "export":
		w.exportMarks()
	case "add", "sort", "move", "copy":
		err = w.win.editMarks(func(root *settings.WebBookmarkNode) error {
			f, _, _ := root.Find(num(q.Get("in")))
			if f == nil || f.URL != "" {
				return errNoMark
			}
			switch what {
			case "add":
				f.Children = append(f.Children, &settings.WebBookmarkNode{Title: title, URL: at})
				return nil
			case "sort":
				f.SortByName()
				return nil
			}
			to, err := strconv.Atoi(q.Get("at"))
			if err != nil || to < 0 || to > len(f.Children) {
				to = len(f.Children)
			}
			return placeMarks(root, f, ids, to, what == "copy")
		})
	case "edit":
		err = w.win.editMarks(func(root *settings.WebBookmarkNode) error {
			if len(ids) != 1 {
				return errNoMark
			}
			m, _, _ := root.Find(ids[0])
			if m == nil || (m.URL == "") != (at == "") {
				return errNoMark
			}
			m.Title, m.URL = title, at
			return nil
		})
	case "remove":
		err = w.win.editMarks(func(root *settings.WebBookmarkNode) error {
			for _, id := range ids {
				if m, in, i := root.Find(id); m != nil { // or it was in a folder that went
					in.Children = slices.Delete(in.Children, i, i+1)
				}
			}
			return nil
		})
	}
	if err != nil {
		w.showActionToast("Couldn't change the bookmarks: "+err.Error(), 4*time.Second)
	}
	w.win.syncMarks()
}

// placeMarks puts the nodes with ids, or copies of them, in f before what is at
// the place to now.
func placeMarks(root, f *settings.WebBookmarkNode, ids []int64, to int, copies bool) error {
	var put []*settings.WebBookmarkNode
	for _, id := range ids {
		m, in, i := root.Find(id)
		if m == nil {
			continue
		}
		below, _, _ := m.Find(f.ID)
		switch {
		case copies:
			put = append(put, copyMarks(m, false))
		case m == f || below != nil:
			return errors.New("a folder can't be put in itself")
		default:
			in.Children = slices.Delete(in.Children, i, i+1)
			if in == f && i < to {
				to--
			}
			put = append(put, m)
		}
	}
	f.Children = slices.Insert(f.Children, min(to, len(f.Children)), put...)
	return nil
}

// openMarks opens the bookmarks with ids: in tabs in the back, the first of them
// in front, or in a new window.
func (w *Tab) openMarks(ids []int64, how string) {
	if w.win.markRoot == nil {
		return
	}
	var at []string
	for _, id := range ids {
		if m, _, _ := w.win.markRoot.Find(id); m != nil && m.URL != "" && fetch.SchemeOf(m.URL) != "javascript" && len(at) < maxTabs {
			at = append(at, m.URL)
		}
	}
	if len(at) == 0 {
		return
	}
	if how == "window" && w.opt.NewWindow != nil {
		w.opt.NewWindow(at[0], func(to *Window) {
			for _, u := range at[1:] {
				to.openTab(u, false)
			}
		})
		return
	}
	for i, u := range at {
		w.win.openTab(u, how == "front" && i == 0)
	}
}

// exportMarks saves the bookmarks as BookmarkHtmlWriter does.
func (w *Tab) exportMarks() {
	root, save := w.win.markRoot, w.opt.SaveDownload
	if root == nil || save == nil {
		return
	}
	data := []byte(marksFile(root))
	name := time.Now().Format("bookmarks_1_2_06.html")
	ctx, cancel := context.WithTimeout(w.ctx, closeWait)
	defer cancel()
	path, err := save(ctx, name, data)
	if err != nil {
		w.showActionToast("Couldn't save the bookmarks: "+err.Error(), 4*time.Second)
		return
	}
	w.showActionToast("Saved "+path, 4*time.Second)
}

func marksFile(root *settings.WebBookmarkNode) string {
	var b strings.Builder
	b.WriteString("<!DOCTYPE NETSCAPE-Bookmark-file-1>\n<!-- This is an automatically generated file.\n     It will be read and overwritten.\n     DO NOT EDIT! -->\n<META HTTP-EQUIV=\"Content-Type\" CONTENT=\"text/html; charset=UTF-8\">\n<TITLE>Bookmarks</TITLE>\n<H1>Bookmarks</H1>\n<DL><p>\n")
	var add func(n *settings.WebBookmarkNode, in string)
	add = func(n *settings.WebBookmarkNode, in string) {
		if n.URL != "" {
			fmt.Fprintf(&b, "%s<DT><A HREF=\"%s\" ADD_DATE=\"%d\">%s</A>\n", in, html.EscapeString(n.URL), n.Created, html.EscapeString(n.Title))
			return
		}
		bar := ""
		if n.ID == settings.BookmarksBar {
			bar = ` PERSONAL_TOOLBAR_FOLDER="true"`
		}
		fmt.Fprintf(&b, "%s<DT><H3 ADD_DATE=\"%d\"%s>%s</H3>\n%s<DL><p>\n", in, n.Created, bar, html.EscapeString(n.Title), in)
		for _, c := range n.Children {
			add(c, in+"    ")
		}
		fmt.Fprintf(&b, "%s</DL><p>\n", in)
	}
	add(root.Children[0], "    ")
	for _, c := range root.Children[1].Children { // which Chromium writes without their folder
		add(c, "    ")
	}
	b.WriteString("</DL><p>\n")
	return b.String()
}
