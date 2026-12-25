package settings

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"godeep/fs/memfs"
)

func treeText(n *WebBookmarkNode) string {
	var out []string
	for _, c := range n.Children {
		s := c.Title
		if c.URL == "" {
			s += "(" + treeText(c) + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestWebBookmarkTree(t *testing.T) {
	ctx := t.Context()
	s := Open(memfs.New("GODEEPDATA"))
	want := func(what, text string) *WebBookmarkNode {
		t.Helper()
		root, err := s.WebBookmarkTree(ctx)
		if err != nil {
			t.Fatal(what, err)
		}
		if got := treeText(root); got != text {
			t.Fatalf("%s: %s, want %s", what, got, text)
		}
		return root
	}
	want("nothing", "Bookmarks bar() Other bookmarks()")
	for _, n := range []string{"a", "b", "c"} { // as an older build does
		if err := s.WebBookmarkPut(ctx, "https://"+n+".test/", n); err != nil {
			t.Fatal(err)
		}
	}
	root := want("three of an older build", "Bookmarks bar(a b c) Other bookmarks()")
	b := root.Children[0].Children[1].ID
	if b <= OtherBookmarks {
		t.Fatalf("b has the id %d", b)
	}
	if _, err := s.WebBookmarkEdit(ctx, func(root *WebBookmarkNode) error {
		m, in, i := root.Find(b)
		in.Children = append(in.Children[:i:i], in.Children[i+1:]...)
		f := &WebBookmarkNode{Title: "Folder", Children: []*WebBookmarkNode{m, {Title: "Inner"}, {Title: "copy of a", URL: "https://a.test/"}}}
		root.Children[1].Children = append(root.Children[1].Children, f)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	root = want("with folders", "Bookmarks bar(a c) Other bookmarks(Folder(b Inner() copy of a))")
	if m, in, i := root.Find(b); m == nil || m.Title != "b" || in.Title != "Folder" || i != 0 || len(root.Marks()) != 4 {
		t.Errorf("b is %v in %v at %d", m, in, i)
	}
	folder, _, _ := root.Find(root.Children[1].Children[0].ID)

	// What fails changes nothing.
	bad := errors.New("no")
	if _, err := s.WebBookmarkEdit(ctx, func(root *WebBookmarkNode) error { root.Children[0].Children = nil; return bad }); !errors.Is(err, bad) {
		t.Error(err)
	}
	want("after a failure", "Bookmarks bar(a c) Other bookmarks(Folder(b Inner() copy of a))")

	// Older builds delete, add and rename in web_bookmarks alone.
	for _, err := range []error{s.WebBookmarkDelete(ctx, "https://b.test/"), s.WebBookmarkPut(ctx, "https://d.test/", "d"), s.WebBookmarkPut(ctx, "https://c.test/", "sea")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want("changed by an older build", "Bookmarks bar(a sea d) Other bookmarks(Folder(Inner() copy of a))")

	// Folders in themselves, or in none, are in the bar.
	id := strconv.FormatInt(folder.ID, 10)
	if _, err := s.Query(ctx, `UPDATE web_bookmark_nodes SET parent = `+id+` WHERE id = `+id, true); err != nil {
		t.Fatal(err)
	}
	want("a folder in itself", "Bookmarks bar(a Folder(Inner() copy of a) sea d) Other bookmarks()") // both have the first place

	if _, err := s.WebBookmarkEdit(ctx, func(root *WebBookmarkNode) error {
		root.Children[0].Children = append(root.Children[0].Children, &WebBookmarkNode{Title: "B", URL: "https://z.test/"})
		root.Children[0].SortByName()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want("sorted", "Bookmarks bar(Folder(Inner() copy of a) a B d sea) Other bookmarks()")
	if list, err := s.WebBookmarks(ctx); err != nil || len(list) != 4 {
		t.Errorf("web_bookmarks has %v, %v", list, err)
	}
}
