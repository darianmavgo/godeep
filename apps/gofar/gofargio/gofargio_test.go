package gofargio

import (
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/cpurender"
	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/ncruces/go-sqlite3"

	"godeep/apps/gofar"
)

// shot lays out the window and draws it on the CPU, as pkg/gioapp does.
// With GOFAR_SHOTS=DIR it also writes DIR/name.png to look at.
func shot(t *testing.T, w *Window, name string, size image.Point) *image.RGBA {
	t.Helper()
	var (
		router input.Router
		ops    op.Ops
		r      cpurender.Renderer
	)
	img := image.NewRGBA(image.Rectangle{Max: size})
	for range 2 { // the second frame sees the first's input areas
		ops.Reset()
		gtx := layout.Context{Ops: &ops, Now: time.Now(), Source: router.Source(),
			Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		w.Frame(gtx)
		router.Frame(&ops)
	}
	r.Render(img, &ops)
	if dir := os.Getenv("GOFAR_SHOTS"); dir != "" {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	return img
}

func theme() *material.Theme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	th.Palette.Bg = dark.page
	return th
}

// open makes a window on target and waits for its page and images.
func open(t *testing.T, target string) *Window {
	t.Helper()
	read := os.ReadFile
	w := New(theme(), Options{
		Open: func(ctx context.Context, target string) (*gofar.Document, error) {
			return gofar.OpenPage(ctx, target, read, nil)
		},
		Images: func(ctx context.Context, doc *gofar.Document, put func(string, image.Image)) {
			gofar.LoadImages(ctx, doc, read, nil, put)
		},
		Go: func(_ string, fn func()) { go fn() },
	}, target)
	t.Cleanup(w.Closed)
	deadline := time.After(10 * time.Second)
	for w.loading || w.doc == nil && w.err == nil {
		select {
		case <-w.Wake():
			w.receive()
		case <-deadline:
			t.Fatal("no page after 10 s")
		}
	}
	// Images arrive after the page.
	for quiet := time.After(300 * time.Millisecond); ; {
		select {
		case <-w.Wake():
			w.receive()
			continue
		case <-quiet:
		}
		break
	}
	return w
}

func TestPageWindow(t *testing.T) {
	dir := t.TempDir()
	const pix = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	page := filepath.Join(dir, "page.html")
	if err := os.WriteFile(page, []byte(`<!doctype html><title>Test page</title><body>
		<header><h1>GoFar</h1><p>A <a href="other.html">link</a>, <b>bold</b>, <em>italic</em> and <code>code</code> in one paragraph that is long enough to wrap onto a second line in the column.</p></header>
		<main><h2>A list</h2><ul><li>one</li><li>two<ol><li>nested</li></ol></li></ul>
		<blockquote><p>Quoted text.</p></blockquote>
		<img src="data:image/png;base64,`+pix+`" width="120" height="40" alt="dot">
		<table><tr><th>key</th><th>value</th></tr><tr><td>a</td><td>1</td></tr></table>
		<pre>func main() {
	println("hi")
}</pre>
		<section><div><article><div><p>Five layers down: <a href="deep.html">still a link</a></p></div></article></div></section></main></body>`), 0o644); err != nil {
		t.Fatal(err)
	}
	w := open(t, page)
	if w.err != nil {
		t.Fatal(w.err)
	}
	if len(w.rows) < 10 || len(w.images) != 1 {
		t.Errorf("%d rows, %d images", len(w.rows), len(w.images))
	}
	shot(t, w, "page", image.Pt(1100, 760))
}

func TestGridWindow(t *testing.T) {
	db := filepath.Join(t.TempDir(), "sample.db")
	conn, err := sqlite3.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.Exec(`
		CREATE TABLE telemetry(id INTEGER PRIMARY KEY, device_id INT, temperature REAL, note TEXT);
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 10000)
		INSERT INTO telemetry SELECT i, i % 5 + 1, round(18 + (i * 7 % 150) / 10.0, 2), CASE WHEN i % 3 = 0 THEN 'calibrated' END FROM n;
		CREATE TABLE devices(id, name);
		CREATE VIEW hot AS SELECT * FROM telemetry WHERE temperature > 30;
		VACUUM INTO '` + db + `';`); err != nil {
		t.Fatal(err)
	}
	w := open(t, db+"/telemetry/-temperature[100:200]")
	g := w.grid()
	if w.err != nil || g == nil {
		t.Fatalf("err %v grid %v", w.err, g)
	}
	if len(g.Rows) != 100 || g.Banquet.Sort != "temperature" || g.Total != 10000 {
		t.Errorf("rows %d sort %q total %d", len(g.Rows), g.Banquet.Sort, g.Total)
	}
	if got, want := w.bar.Text(), db+"/telemetry/-temperature[100:200]"; got != want {
		t.Errorf("bar %q, want %q", got, want)
	}
	shot(t, w, "grid", image.Pt(1100, 760))
}
