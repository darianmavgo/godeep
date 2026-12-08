package settings

import (
	"context"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/gdl"
)

const uiBar = `@doc "bar";
bar: row { height: 32px; gap: 6px;
  logo: icon { src: "gopher"; }
  spacer {}
  clock: text { bind: signal(clock); format: "15:04"; on-click: "cal"; }
}
`

func mustDoc(t *testing.T, src string) *gdl.Doc {
	t.Helper()
	d, err := gdl.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestUIDocSaveLoad(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	d := mustDoc(t, uiBar)
	if err := s.SaveUIDoc(ctx, d); err != nil {
		t.Fatal(err)
	}
	got, err := s.UIDoc(ctx, "bar")
	if err != nil {
		t.Fatal(err)
	}
	if gdl.Format(got) != gdl.Format(d) {
		t.Fatalf("loaded:\n%s\nwant:\n%s", gdl.Format(got), gdl.Format(d))
	}
	docs, err := s.UIDocs(ctx)
	if err != nil || len(docs) != 1 || docs[0].Name != "bar" || docs[0].Source != UIUser || docs[0].Nodes != 4 {
		t.Fatalf("UIDocs = %+v, %v", docs, err)
	}
	if _, err := s.UIDoc(ctx, "nope"); err == nil {
		t.Error("loaded a missing document")
	}
	// Saving again replaces, it doesn't merge.
	if err := s.SaveUIDoc(ctx, mustDoc(t, `@doc "bar"; row { }`)); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.UIDoc(ctx, "bar"); got == nil || len(got.Root.Children) != 0 {
		t.Fatalf("after replace: %v", got)
	}
}

func TestUIDocSQLEdit(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.SaveUIDoc(ctx, mustDoc(t, uiBar)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Query(ctx, `UPDATE ui_node SET props = json_set(props, '$.height', '40px') WHERE doc = 'bar' AND id = 'bar'`, true); err != nil {
		t.Fatal(err)
	}
	d, err := s.UIDoc(ctx, "bar")
	if err != nil {
		t.Fatal(err)
	}
	if d.Root.Value("height") != "40px" {
		t.Fatalf("height %q after the SQL edit", d.Root.Value("height"))
	}
	// A bad edit is caught on load, with the node named.
	if _, err := s.Query(ctx, `UPDATE ui_node SET props = '{"height": "tall"}' WHERE doc = 'bar' AND id = 'bar'`, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UIDoc(ctx, "bar"); err == nil || !strings.Contains(err.Error(), "bar bar: height") {
		t.Fatalf("bad edit loaded: %v", err)
	}
	res, err := s.Query(ctx, `SELECT id, bind, actions FROM ui_tree WHERE doc = 'bar' AND id = 'clock'`, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 || res.Rows[0][1] != "signal(clock)" || res.Rows[0][2] != "click: cal" {
		t.Fatalf("ui_tree: %+v", res.Rows)
	}
}

func TestUIDocSeed(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	v1 := mustDoc(t, uiBar)
	if wrote, err := s.SeedUIDoc(ctx, v1); err != nil || !wrote {
		t.Fatalf("first seed: %v %v", wrote, err)
	}
	if wrote, err := s.SeedUIDoc(ctx, v1); err != nil || wrote {
		t.Fatalf("same seed again wrote: %v %v", wrote, err)
	}
	v2 := mustDoc(t, strings.Replace(uiBar, "32px", "30px", 1))
	if wrote, err := s.SeedUIDoc(ctx, v2); err != nil || !wrote {
		t.Fatalf("newer built-in: %v %v", wrote, err)
	}
	mine := mustDoc(t, strings.Replace(uiBar, "32px", "48px", 1))
	if err := s.SaveUIDoc(ctx, mine); err != nil {
		t.Fatal(err)
	}
	if wrote, err := s.SeedUIDoc(ctx, v2); err != nil || wrote {
		t.Fatalf("seed overwrote the user's document: %v %v", wrote, err)
	}
	if d, _ := s.UIDoc(ctx, "bar"); d == nil || d.Root.Value("height") != "48px" {
		t.Fatal("user's document changed")
	}
}
