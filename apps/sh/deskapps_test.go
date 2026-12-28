package sh

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/cpurender"
	"gioui.org/f32"
	"gioui.org/io/event"
	ginput "gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"godeep/kernel/wm"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
)

// appDriver runs a Gio app through Gio's own event router, without a
// window: each act is delivered and followed by a frame. With
// DESKAPPS_PNG=DIR, shot writes what the app looks like there.
type appDriver struct {
	t      *testing.T
	app    GioApp
	size   image.Point
	router ginput.Router
	ops    op.Ops
	now    time.Duration
	r      cpurender.Renderer
}

func (d *appDriver) frame() {
	for range 2 { // a focus or a click takes effect in the frame after
		d.ops.Reset()
		gtx := layout.Context{Ops: &d.ops, Now: time.Unix(0, int64(d.now)), Source: d.router.Source(),
			Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(d.size)}
		d.app.Frame(gtx)
		d.router.Frame(&d.ops)
	}
}

func (d *appDriver) act(evs ...event.Event) {
	for _, e := range evs {
		d.router.Queue(e)
		d.frame()
	}
}

func (d *appDriver) click(x, y int, mods key.Modifiers) {
	d.now += 10 * time.Millisecond
	p := pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(float32(x), float32(y)), Modifiers: mods, Time: d.now}
	q := p
	q.Kind, q.Buttons = pointer.Release, 0
	d.act(p, q)
}

func (d *appDriver) key(n key.Name, mods key.Modifiers) {
	d.act(key.Event{Name: n, Modifiers: mods, State: key.Press}, key.Event{Name: n, Modifiers: mods, State: key.Release})
}

func (d *appDriver) typed(s string) {
	sel := d.router.EditorState().Selection.Range
	d.act(key.EditEvent{Range: sel, Text: s})
}

func (d *appDriver) shot(name string) {
	dir := os.Getenv("DESKAPPS_PNG")
	if dir == "" {
		return
	}
	img := image.NewRGBA(image.Rectangle{Max: d.size})
	d.r.Render(img, &d.ops)
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		d.t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		d.t.Fatal(err)
	}
}

func deskTheme(t *testing.T) wm.Theme {
	t.Helper()
	sheet, err := wm.Style(defaultStyle)
	if err != nil {
		t.Fatal(err)
	}
	th, _, err := wm.FromSheet(sheet, 1)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

func TestFilesWindow(t *testing.T) {
	_, env, data, ram := filesEnv(t)
	put(t, ram, "notes/plan.txt", "Buy milk\nCall Dana\n")
	put(t, ram, "notes/a.txt", "a")
	put(t, ram, "notes/deep/x", "x")
	put(t, data, "godeep/log.txt", "x")
	a := newFilesApp(env, "/ram/notes", nil)(gioTheme(deskTheme(t), nil, nil), func() {}).(*filesApp)
	d := &appDriver{t: t, app: a, size: image.Pt(860, 520)}
	d.frame()
	names := func() string {
		var out []string
		for _, r := range a.rows {
			out = append(out, r.name)
		}
		return strings.Join(out, " ")
	}
	if names() != "a.txt deep plan.txt" {
		t.Fatalf("lists %q", names())
	}
	const x, top = fSideW + fPad + 60, fBarH + fHeadH
	row := func(i int) int { return top + i*fRowH + fRowH/2 }
	d.click(x, row(2), 0)
	if len(a.sel) != 1 || !a.sel["plan.txt"] {
		t.Fatalf("a click chose %v", a.sel)
	}
	d.shot("files")
	d.key(key.NameSpace, 0)
	if !strings.Contains(a.peekText, "Call Dana") {
		t.Errorf("Space shows %q", a.peekText)
	}
	d.shot("files-peek")
	d.key(key.NameSpace, 0)

	// Return renames, the name without its extension selected.
	d.key(key.NameReturn, 0)
	d.shot("files-rename")
	d.typed("list")
	d.key(key.NameReturn, 0)
	if names() != "a.txt deep list.txt" || !a.sel["list.txt"] {
		t.Fatalf("renamed: %q %v %s", names(), a.sel, a.note)
	}
	d.click(x, row(0), 0)
	d.now += time.Second
	d.click(x, row(2), key.ModCommand)
	if len(a.sel) != 2 {
		t.Errorf("Cmd+click: %v", a.sel)
	}
	// A drop on the folder moves the files in.
	a.Drop(wm.Drop{Drag: wm.Drag{Paths: a.chosenPaths()}, At: image.Pt(x, row(1))})
	d.frame()
	if !has(ram, "notes/deep/a.txt", "a") || names() != "deep" {
		t.Fatalf("dropped: %q %s", names(), a.note)
	}
	d.now += time.Second
	d.click(x, row(0), 0)
	d.click(x, row(0), 0)
	if a.at != "/ram/notes/deep" || names() != "a.txt list.txt x" {
		t.Fatalf("a double click: %s %q", a.at, names())
	}
	d.key("A", key.ModCommand)
	d.key(key.NameDeleteBackward, key.ModCommand)
	if names() != "" {
		t.Errorf("Cmd+Delete left %q %s", names(), a.note)
	}
	d.key(key.NameUpArrow, key.ModCommand)
	if a.at != "/ram/notes" || !a.sel["deep"] {
		t.Errorf("Cmd+Up: %s %v", a.at, a.sel)
	}
	// The trash, from the sidebar; put everything back.
	d.click(40, 10+len(a.side)*fRowH-fRowH/2, 0)
	if a.at != inTrash || len(a.rows) != 3 {
		t.Fatalf("the trash: %s %q", a.at, names())
	}
	d.key("A", key.ModCommand)
	d.shot("files-trash")
	a.restore()
	d.frame()
	if !has(ram, "notes/deep/list.txt", "Buy milk\nCall Dana\n") || names() != "" {
		t.Errorf("put back: %q %s", names(), a.note)
	}
	d.key("[", key.ModCommand)
	d.key("N", key.ModCommand|key.ModShift)
	d.typed("New")
	d.key(key.NameReturn, 0)
	if !strings.Contains(names(), "New") || a.renaming != "" {
		t.Errorf("a new folder: %q %s", names(), a.note)
	}
}

// The Files window as the dialog that a page's file field opens.
func TestChooseFiles(t *testing.T) {
	_, env, _, ram := filesEnv(t)
	put(t, ram, "in/logins.csv", "a,b")
	put(t, ram, "in/plan.txt", "x")
	put(t, ram, "in/deep/More.CSV", "c,d")
	open := func(ask content.FileAsk) (*filesApp, *appDriver, *bool) {
		closed := new(bool)
		k := &filePick{FileAsk: ask, answer: make(chan []string, 1)}
		a := newFilePick(env, "/ram/in", nil, k)(gioTheme(deskTheme(t), nil, nil), func() { *closed = true }).(*filesApp)
		d := &appDriver{t: t, app: a, size: image.Pt(860, 560)}
		d.frame()
		return a, d, closed
	}
	names := func(a *filesApp) string {
		var out []string
		for _, r := range a.rows {
			out = append(out, r.name)
		}
		return strings.Join(out, " ")
	}
	const x, top = fSideW + fPad + 60, fBarH + fHeadH
	row := func(i int) int { return top + i*fRowH + fRowH/2 }
	csv := content.FileAsk{About: "CSV Files", Ends: []string{"csv"}}

	a, d, closed := open(csv)
	if names(a) != "deep logins.csv" {
		t.Errorf("it lists %q", names(a))
	}
	d.shot("choose")
	d.click(x, row(1), 0)
	d.key(key.NameDeleteBackward, key.ModCommand) // changes nothing
	if !has(ram, "in/logins.csv", "a,b") {
		t.Fatal("the dialog deletes files")
	}
	d.now += time.Second
	d.click(x, row(0), 0)
	d.click(x, row(0), 0)
	if a.at != "/ram/in/deep" || *closed {
		t.Fatalf("the folder: at %s, closed %v", a.at, *closed)
	}
	d.click(x, row(0), 0)
	d.key(key.NameReturn, 0)
	got := <-a.pick.answer
	if !*closed || len(got) != 1 {
		t.Fatalf("chosen: %q, closed %v", got, *closed)
	}
	files, err := readChosen(t.Context(), env, got)
	if err != nil || len(files) != 1 || files[0].Name != "More.CSV" || string(files[0].Data) != "c,d" {
		t.Errorf("read: %d, %v", len(files), err)
	}
	if err := deleteFile(t.Context(), env, files[0].Path); err != nil || has(ram, "in/deep/More.CSV", "c,d") {
		t.Error("deleted:", err)
	}

	for _, several := range []bool{false, true} {
		a, d, _ = open(content.FileAsk{Several: several})
		d.click(x, row(1), 0)
		d.now += time.Second
		d.click(x, row(2), key.ModCommand)
		if n := len(a.sel); (n == 2) != several {
			t.Errorf("several %v: %d are chosen", several, n)
		}
	}

	a, d, closed = open(csv)
	d.key(key.NameEscape, 0)
	if got := <-a.pick.answer; got != nil || !*closed {
		t.Errorf("Esc: %q, closed %v", got, *closed)
	}
	a, _, _ = open(csv)
	a.Closed()
	if got := <-a.pick.answer; got != nil {
		t.Errorf("closed: %q", got)
	}
}

func TestSearchWindow(t *testing.T) {
	ctx, env, data, ram := filesEnv(t)
	put(t, ram, "notes/holiday plan.txt", "x")
	put(t, ram, "notes/player.txt", "x")
	st := settings.Open(data)
	if _, _, err := indexVolume(ctx, env, st, "ram", 0); err != nil {
		t.Fatal(err)
	}
	closed := false
	a := &searchApp{dk: &desktop{env: env}, ctx: ctx, th: gioTheme(deskTheme(t), nil, nil), close: func() { closed = true }}
	a.field.SingleLine = true
	a.list.Axis = layout.Vertical
	d := &appDriver{t: t, app: a, size: image.Pt(640, 420)}
	d.frame()
	d.typed("play")
	if len(a.hits) != 2 || a.hits[0].title != "Player" || a.hits[1].title != "player.txt" {
		t.Fatalf("%+v", a.hits)
	}
	d.key(key.NameDownArrow, 0)
	if a.sel != 1 {
		t.Errorf("down: %d", a.sel)
	}
	d.shot("search")
	a.field.SetText("12*(3+4)")
	d.frame()
	if len(a.hits) == 0 || a.hits[0].title != "84" {
		t.Errorf("%+v", a.hits)
	}
	d.shot("search-sum")
	d.key(key.NameEscape, 0)
	if !closed {
		t.Error("Esc doesn't close it")
	}
}

func TestShotsWindow(t *testing.T) {
	ctx, env, data, _ := filesEnv(t)
	st := settings.Open(data)
	img := image.NewRGBA(image.Rect(0, 0, 900, 600))
	for i := range img.Pix {
		img.Pix[i] = byte(i / 4 % 900 / 4)
		if i%4 == 3 {
			img.Pix[i] = 0xff
		}
	}
	var buf strings.Builder
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for range 3 {
		id, err := st.AddScreenshot(ctx, settings.Screenshot{Name: "s.png", Width: 900, Height: 600, PNG: []byte(buf.String())})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	a := newShotApp(ctx, env, st, ids[0])(gioTheme(deskTheme(t), nil, nil), func() {}).(*shotApp)
	d := &appDriver{t: t, app: a, size: image.Pt(900, 520)}
	d.frame()
	if a.cur != 2 || a.size != image.Pt(900, 600) {
		t.Fatalf("opened on %d, %v", a.cur, a.size)
	}
	d.shot("shots")
	a.export()
	if ents, err := data.ReadDir("Screenshots"); err != nil || len(ents) != 1 {
		t.Errorf("saved %v %v", ents, err)
	}
	d.key(key.NameDeleteBackward, key.ModCommand)
	if len(a.all) != 2 {
		t.Errorf("%d left", len(a.all))
	}
}

// TestFilesDragStarts: pressing a file and moving starts a drag once the
// pointer has gone a few dp, and a click doesn't.
func TestFilesDragStarts(t *testing.T) {
	_, env, _, ram := filesEnv(t)
	put(t, ram, "n/a.txt", "a")
	a := newFilesApp(env, "/ram/n", nil)(gioTheme(deskTheme(t), nil, nil), func() {}).(*filesApp)
	d := &appDriver{t: t, app: a, size: image.Pt(860, 520)}
	d.frame()
	at := f32.Pt(fSideW+fPad+60, fBarH+fHeadH+10)
	e := pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at, Time: time.Second}
	d.act(e)
	e.Kind = pointer.Move
	e.Position = at.Add(f32.Pt(3, 3))
	d.act(e)
	if !a.pressed || !a.sel["a.txt"] {
		t.Fatalf("after 3 dp: pressed %v, chosen %v", a.pressed, a.sel)
	}
	e.Position = at.Add(f32.Pt(20, 20))
	d.act(e)
	if a.pressed {
		t.Error("20 dp don't start a drag")
	}
	e.Kind, e.Buttons = pointer.Release, 0
	d.act(e)
	// A press right after a drag isn't a double click: it opens nothing.
	e.Kind, e.Buttons, e.Position, e.Time = pointer.Press, pointer.ButtonPrimary, at, e.Time+200*time.Millisecond
	d.act(e)
	if !a.pressed {
		t.Error("a press after a drag counted as a double click")
	}
}
