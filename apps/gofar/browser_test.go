package gofar

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"
)

func TestParseBanquet(t *testing.T) {
	cases := []struct {
		in    string
		want  Banquet
		canon string
	}{
		{"sample.db", Banquet{Dataset: "sample.db"}, "sample.db"},
		{"/tmp/x/sample.db/telemetry", Banquet{Dataset: "/tmp/x/sample.db", Table: "telemetry"}, "/tmp/x/sample.db/telemetry"},
		{"sample.db/t/-Open", Banquet{Dataset: "sample.db", Table: "t", Sort: "Open", Desc: true}, "sample.db/t/-Open"},
		{"sample.db/t/id,-Open,Close", Banquet{Dataset: "sample.db", Table: "t", Select: []string{"id", "Open", "Close"}, Sort: "Open", Desc: true}, "sample.db/t/id,-Open,Close"},
		{"sample.db/t[100:200]", Banquet{Dataset: "sample.db", Table: "t", Start: 100, End: 200, HasSlice: true}, "sample.db/t[100:200]"},
		{"sample.db/t/a,b[0:25]", Banquet{Dataset: "sample.db", Table: "t", Select: []string{"a", "b"}, End: 25, HasSlice: true}, "sample.db/t/a,b[0:25]"},
		{"sample.db/t?device_id=3&temp>=20.5", Banquet{Dataset: "sample.db", Table: "t", Where: []Cond{{"device_id", "=", "3"}, {"temp", ">=", "20.5"}}}, "sample.db/t?device_id=3&temp>=20.5"},
		{"sample.db/t/id,Close?sort=Open&order=desc", Banquet{Dataset: "sample.db", Table: "t", Select: []string{"id", "Close"}, Sort: "Open", Desc: true}, ""},
		{"ram:data.sqlite3/my%20table", Banquet{Dataset: "ram:data.sqlite3", Table: "my table"}, "ram:data.sqlite3/my%20table"},
	}
	for _, c := range cases {
		got, ok := ParseBanquet(c.in)
		if !ok {
			t.Errorf("%q: not a Banquet URL", c.in)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q:\n got %+v\nwant %+v", c.in, got, c.want)
		}
		if c.canon != "" && got.String() != c.canon {
			t.Errorf("%q: String() = %q, want %q", c.in, got.String(), c.canon)
		}
		if again, _ := ParseBanquet(got.String()); c.canon != "" && !reflect.DeepEqual(again, got) {
			t.Errorf("%q: round trip %+v", c.in, again)
		}
	}
	for _, s := range []string{"https://example.com", "notes.txt", "darianhickman.com/about"} {
		if _, ok := ParseBanquet(s); ok {
			t.Errorf("%q parsed as a Banquet URL", s)
		}
	}
}

func TestBanquetSQLBindsValues(t *testing.T) {
	b, _ := ParseBanquet(`x.db/t"t/-a?b=1' OR 1=1`)
	q, args := b.SQL()
	if want := `SELECT * FROM "t""t" WHERE "b" = ? ORDER BY "a" DESC LIMIT 100 OFFSET 0`; q != want {
		t.Errorf("SQL = %s\nwant  %s", q, want)
	}
	if !reflect.DeepEqual(args, []string{"1' OR 1=1"}) {
		t.Errorf("args = %q", args)
	}
}

func buildPage(t *testing.T, src string) *Block {
	t.Helper()
	doc, err := DetectAndParse("page.html", []byte(src))
	if err != nil || doc.Blocks == nil {
		t.Fatalf("DetectAndParse: %v", err)
	}
	return doc.Blocks
}

func TestBlocksStopAtFourLayers(t *testing.T) {
	page := buildPage(t, `<!doctype html><body>
		<main><section><article><div><p>deep <a href="/x">link</a> text</p><img src="a.png"></div></article></section></main>
		<p>Hello <b>world</b>, again.</p></body>`)
	if d := page.Depth(); d != MaxLayers {
		t.Fatalf("Depth = %d, want %d", d, MaxLayers)
	}
	var deep *Block
	page.Walk(func(b *Block) {
		if b.Tag == "div" {
			deep = b
		}
		if b.Tag == "p" && b.Layer > MaxLayers {
			t.Errorf("a <p> got a box at layer %d", b.Layer)
		}
	})
	if deep == nil || deep.Layer != 4 {
		t.Fatalf("the <div> should be the layer-4 box: %+v", deep)
	}
	if got := deep.Text(); !strings.Contains(got, "deep link text") {
		t.Errorf("flattened text = %q", got)
	}
	var link, img bool
	deep.Walk(func(b *Block) {
		for _, s := range b.Spans {
			link = link || (s.Href == "/x" && s.Text == "link")
		}
		img = img || (b.Kind == BlockImage && b.Src == "a.png")
	})
	if !link || !img {
		t.Errorf("deep content lost its link (%v) or image (%v)", link, img)
	}
	last := page.Children[len(page.Children)-1]
	if got := last.Text(); got != "Hello world, again." {
		t.Errorf("inline spacing: %q", got)
	}
}

func TestBlocksStructure(t *testing.T) {
	page := buildPage(t, `<body><h2>Title</h2><ol><li>one</li><li>two</li></ol>
		<table><tr><th>k</th><th>v</th></tr><tr><td>a</td><td>1</td></tr></table>
		<pre>line 1
  line 2</pre><script>bad()</script><div hidden>secret</div></body>`)
	kinds := []BlockKind{}
	for _, c := range page.Children {
		kinds = append(kinds, c.Kind)
	}
	if want := []BlockKind{BlockHeading, BlockList, BlockTable, BlockPre}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	if page.Children[0].Level != 2 {
		t.Error("h2 level")
	}
	if l := page.Children[1]; !l.Ordered || l.Children[1].Index != 2 {
		t.Error("ordered list numbering")
	}
	if tb := page.Children[2]; len(tb.Children) != 2 || !tb.Children[0].Children[0].Header {
		t.Errorf("table rows: %d", len(tb.Children))
	}
	if got := page.Children[3].Text(); got != "line 1\n  line 2" {
		t.Errorf("pre = %q", got)
	}
	if strings.Contains(page.Text(), "bad()") || strings.Contains(page.Text(), "secret") {
		t.Error("script or hidden content shown")
	}
}

func TestResolveHrefLocal(t *testing.T) {
	cases := [][3]string{
		{"ram:site/index.html", "img/a.png", "ram:site/img/a.png"},
		{"/home/u/page.html", "../b.png", "/home/b.png"},
		{"ram:site/index.html", "#top", "ram:site/index.html"},
		{"https://ex.com/a/b.html", "c.png", "https://ex.com/a/c.png"},
	}
	for _, c := range cases {
		if got := ResolveHref(c[0], c[1]); got != c[2] {
			t.Errorf("ResolveHref(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

// sampleDB writes a small SQLite file and returns its path.
func sampleDB(t *testing.T) string {
	t.Helper()
	conn, err := sqlite3.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	path := filepath.Join(t.TempDir(), "sample.db")
	if err := conn.Exec(`
		CREATE TABLE telemetry(id INTEGER PRIMARY KEY, device_id INT, temperature REAL, note TEXT);
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 250)
		INSERT INTO telemetry SELECT i, i % 5, 20 + (i % 13), CASE WHEN i % 2 THEN 'odd' END FROM n;
		CREATE TABLE _style(k, v);
		CREATE VIEW hot AS SELECT * FROM telemetry WHERE temperature > 30;
		VACUUM INTO '` + path + `';`); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOpenBanquetGrid(t *testing.T) {
	path := sampleDB(t)
	ctx := context.Background()
	doc, err := Open(ctx, path+"/telemetry/id,-temperature[10:15]?device_id=2", os.ReadFile, nil)
	if err != nil {
		t.Fatal(err)
	}
	g := doc.Grid
	if doc.Kind != KindSQLite || g == nil {
		t.Fatalf("kind %v grid %v (%v)", doc.Kind, g, doc.Lines)
	}
	if !reflect.DeepEqual(g.Columns, []string{"id", "temperature"}) || len(g.Rows) != 5 || g.Total != 50 {
		t.Errorf("columns %v rows %d total %d", g.Columns, len(g.Rows), g.Total)
	}
	if len(g.Tables) != 3 || g.Tables[len(g.Tables)-1].Name != "hot" || !g.Tables[len(g.Tables)-1].View {
		t.Errorf("tables %+v", g.Tables)
	}
	// The file alone: its first table that isn't metadata.
	doc, err = Open(ctx, path, os.ReadFile, nil)
	if err != nil || doc.Grid == nil {
		t.Fatal(err)
	}
	if doc.Grid.Banquet.Table != "telemetry" || len(doc.Grid.Rows) != DefaultSlice || doc.Grid.Rows[1][3].Null != true {
		t.Errorf("first table %q rows %d", doc.Grid.Banquet.Table, len(doc.Grid.Rows))
	}
}

func TestLoadImagesLocal(t *testing.T) {
	dir := t.TempDir()
	page := filepath.Join(dir, "page.html")
	// A 1x1 PNG as a data URL and the same bytes as a file beside the page.
	const pix = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	if err := os.WriteFile(page, []byte(`<body><img src="data:image/png;base64,`+pix+`"><div><img src="dot.png"></div></body>`), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, _ := decodeDataURL("data:image/png;base64," + pix)
	if err := os.WriteFile(filepath.Join(dir, "dot.png"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(context.Background(), page, os.ReadFile, nil)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	doc.Blocks.Walk(func(b *Block) {
		if b.Kind == BlockImage && b.Image != nil {
			n++
		}
	})
	if n != 2 {
		t.Errorf("%d of 2 images loaded", n)
	}
}
