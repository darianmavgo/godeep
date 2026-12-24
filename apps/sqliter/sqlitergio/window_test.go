package sqlitergio

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/cpurender"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/ncruces/go-sqlite3"

	"godeep/apps/sqliter"
	"godeep/pkg/panel"
)

// desk runs a window's frames against a real input router.
type desk struct {
	t      *testing.T
	w      *Window
	router input.Router
	ops    op.Ops
}

var size = image.Pt(1000, 640)

func (d *desk) frame() {
	d.ops.Reset()
	d.w.Frame(layout.Context{Ops: &d.ops, Now: time.Now(), Source: d.router.Source(),
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)})
	d.router.Frame(&d.ops)
}

// settle draws until the load under way is shown.
func (d *desk) settle() {
	d.t.Helper()
	d.frame()
	for d.w.loading {
		select {
		case <-d.w.Wake():
		case <-time.After(10 * time.Second):
			d.t.Fatal("still reading after 10 s")
		}
		d.frame()
	}
	d.frame()
}

func (d *desk) click(x, y float32) {
	d.t.Helper()
	at := f32.Pt(x, y)
	for _, k := range []pointer.Kind{pointer.Press, pointer.Release} {
		d.router.Queue(pointer.Event{Kind: k, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
	}
	d.frame()
	d.settle()
}

func TestWindow(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sample.db")
	conn, err := sqlite3.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.Exec(`
		CREATE TABLE devices(id, name);
		INSERT INTO devices VALUES (1, 'lamp'), (2, 'fan');
		CREATE TABLE telemetry(id INTEGER PRIMARY KEY, temperature REAL, note TEXT);
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 1000)
		INSERT INTO telemetry SELECT i, 18 + (i * 7 % 150) / 10.0, CASE WHEN i % 3 = 0 THEN 'calibrated' END FROM n;
		CREATE VIEW hot AS SELECT * FROM telemetry WHERE temperature > 30;
		VACUUM INTO '` + file + `';`); err != nil {
		t.Fatal(err)
	}
	th := panel.Theme(rgb(0x2b2d31), rgb(0xe8eaed), rgb(0x00bcd7), nil, nil)
	d := &desk{t: t, w: New(th, Options{
		Open: func(ctx context.Context, target string) (*sqliter.Grid, error) {
			return sqliter.Open(ctx, target, func(_ context.Context, p string) ([]byte, error) { return os.ReadFile(p) })
		},
		Go: func(_ string, fn func()) { go fn() },
	}, file)}
	defer d.w.Closed()
	shown := func(want string) {
		t.Helper()
		if d.w.err != nil || d.w.grid == nil {
			t.Fatalf("err %v", d.w.err)
		}
		if got := strings.TrimPrefix(d.w.bar.Text(), file); got != want {
			t.Fatalf("shows %q, want %q", got, want)
		}
	}
	d.settle()
	shown("/devices")

	d.w.pick("telemetry").Click()
	d.settle()
	shown("/telemetry")
	if n := len(d.w.grid.Rows); n != 100 || d.w.grid.Total != 1000 {
		t.Errorf("%d of %d rows", n, d.w.grid.Total)
	}
	d.w.cols[1].Click()
	d.settle()
	shown("/telemetry/+temperature")
	d.w.next.Click()
	d.settle()
	shown("/telemetry/+temperature[100:200]")
	d.w.back.Click()
	d.settle()
	shown("/telemetry/+temperature")

	// With the mouse: the first column's header, right of the list and the
	// row numbers.
	d.click(float32(sideW)+float32(gutterW)+30, d.headerY())
	shown("/telemetry/+id")

	var r cpurender.Renderer
	img := image.NewRGBA(image.Rectangle{Max: size})
	r.Render(img, &d.ops)
	if dir := os.Getenv("SQLITER_SHOTS"); dir != "" {
		f, err := os.Create(filepath.Join(dir, "sqliter.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	d.w.open(filepath.Join(filepath.Dir(file), "none.db"))
	d.settle()
	if d.w.err == nil {
		t.Error("a file that isn't there opened")
	}
	d.w.back.Click()
	d.settle()
	shown("/telemetry/+id")
}

func rgb(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
}

// headerY is the middle of the header, which is under the toolbar.
func (d *desk) headerY() float32 {
	var ops op.Ops
	bar := d.w.toolbar(layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: size}})
	return float32(bar.Size.Y) + float32(rowH)/2
}
