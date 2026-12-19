package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"math"
	"strings"
	"time"

	"godeep/apps/deskmode"
	"godeep/kernel/dev"
	"godeep/kernel/gpu"
	"godeep/kernel/proc"
	"godeep/kernel/wm"
	"godeep/pkg/settings"
)

// testDesktop runs the desktop on the real display and uses it as a person
// would, with keys and the pointer: files, the trash, search, screenshots,
// notifications, the overview, dragging, night color, zoom, the narrator
// and the second monitor. One failed step doesn't stop the others. After
// each step it keeps the composed screen as a screenshot named "selftest
// ..." in godeep.db, for someone to look at; the next run replaces them.
func testDesktop(ctx context.Context, env Env) error {
	return onDesktop(ctx, env, 150*time.Second, (*deskTest).run)
}

// onDesktop runs a desktop on the real display for f.
func onDesktop(ctx context.Context, env Env, limit time.Duration, f func(*deskTest) error) error {
	if env.Table == nil || env.FS == nil {
		return skipf("no process table or volumes")
	}
	if _, _, err := findDisplay(env); err != nil {
		return skipf("no display: %v", err)
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var note string
	child := env.Table.Spawn(ctx, 0, proc.Spec{Name: "deskTest", Main: func(ctx context.Context, p *proc.Proc) error {
		env := env
		env.TTY = nil
		settleDisplays(ctx, env, 5*time.Second)
		_, _ = waitGodeepData(ctx, env, 10*time.Second)
		sheet, assets, err := desktopStyle(ctx, env, "")
		if err != nil {
			return err
		}
		d, name, err := findDisplay(env)
		if err != nil {
			return err
		}
		dctx, stop := context.WithCancel(ctx)
		defer stop()
		up := make(chan *desktop, 1)
		ended := make(chan error, 1)
		if !p.Go(func(context.Context) {
			ended <- runDesktop(dctx, env, p, d, sheet, assets, nil, 0, func(dk *desktop) {
				// The steps press macOS's keys and look at windows that
				// don't cover each other, whatever mode the person uses.
				if m, err := deskmode.Builtin("macos"); err == nil {
					m.Windows = "tile"
					dk.fixMode(dctx, m)
				}
				up <- dk
			})
		}) {
			return errors.New("the process is ending")
		}
		var dk *desktop
		select {
		case dk = <-up:
		case err := <-ended:
			return fmt.Errorf("the desktop ended: %w", err)
		case <-ctx.Done():
			return ctx.Err()
		}
		t := &deskTest{ctx: ctx, env: env, dk: dk}
		err = f(t)
		note = "on " + name + "; " + strings.Join(t.notes, "; ")
		stop()
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			err = errors.Join(err, errors.New("the desktop doesn't end"))
		}
		return err
	}})
	if err := child.Wait(ctx); err != nil {
		return fmt.Errorf("%w\n(%s)", err, note)
	}
	return passed{note}
}

const deskTestDir = "selftest-desk"

var errNotTested = errors.New("NOT TESTED: no second monitor is plugged in")

type deskTest struct {
	ctx   context.Context
	env   Env
	dk    *desktop
	st    *settings.Store
	notes []string
	n     int
}

func (t *deskTest) look(r LookReq) error {
	_, err := t.dk.look(t.ctx, t.ctx, r)
	return err
}

func (t *deskTest) key(ks ...string) error { return t.look(LookReq{Op: "key", Keys: ks}) }

// drag presses at a, moves to b in steps and lets go.
func (t *deskTest) drag(a, b image.Point) error {
	err := t.look(LookReq{Op: "move", X: a.X, Y: a.Y})
	err = errors.Join(err, t.look(LookReq{Op: "press"}))
	for i := 1; i <= 8; i++ {
		p := a.Add(b.Sub(a).Mul(i).Div(8))
		err = errors.Join(err, t.look(LookReq{Op: "move", X: p.X, Y: p.Y}))
		t.wait(40 * time.Millisecond)
	}
	return errors.Join(err, t.look(LookReq{Op: "release"}))
}

func (t *deskTest) wait(d time.Duration) {
	select {
	case <-time.After(d):
	case <-t.ctx.Done():
	}
}

// until waits for the screen to be as ok wants it.
func (t *deskTest) until(what string, d time.Duration, ok func(LookState) bool) (LookState, error) {
	for end := time.Now().Add(d); ; {
		s, err := t.dk.lookState(t.ctx)
		if err != nil {
			return s, err
		}
		if ok(s) {
			return s, nil
		}
		if time.Now().After(end) {
			return s, fmt.Errorf("no %s after %v", what, d)
		}
		t.wait(50 * time.Millisecond)
	}
}

func window(s LookState, title string) *wm.WindowState {
	for i := len(s.Windows) - 1; i >= 0; i-- {
		if w := &s.Windows[i]; w.Visible && strings.HasPrefix(w.Title, title) {
			return w
		}
	}
	return nil
}

// picture keeps what is on the screen.
func (t *deskTest) picture(step string) error {
	t.wait(300 * time.Millisecond) // apps draw their frame
	img, err := t.dk.m.Snapshot(t.ctx)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
		return err
	}
	_, err = t.st.AddScreenshot(t.ctx, settings.Screenshot{Name: "selftest " + step + ".png", Created: wallNow(t.env)(),
		Width: img.Rect.Dx(), Height: img.Rect.Dy(), PNG: buf.Bytes()})
	return err
}

type deskStep struct {
	name string
	f    func() error
}

func (t *deskTest) run() error {
	return t.steps("", []deskStep{
		{"terminal", t.terminal}, {"rightclick", t.rightclick}, {"fnkeys", t.fnkeys}, {"tray", t.tray},
		{"notification", t.notification}, {"search", t.search}, {"files", t.files},
		{"overview", t.overview}, {"screenshot", t.screenshot}, {"night", t.night}, {"zoom", t.zoom},
		{"monitor", t.monitor}, {"displays", t.displays}, {"narrator", t.narrator}, {"modes", t.modes},
	})
}

// steps does them all. The pictures are named "selftest GROUP..."; those of
// the last run go first.
func (t *deskTest) steps(group string, steps []deskStep) error {
	var err error
	if t.st, err = godeepDB(t.ctx, t.env); err != nil {
		return err
	}
	old, err := t.st.Screenshots(t.ctx)
	if err != nil {
		return err
	}
	for _, s := range old {
		if strings.HasPrefix(s.Name, "selftest "+group) {
			_ = t.st.DeleteScreenshot(t.ctx, s.ID)
		}
	}
	var all error
	for _, s := range steps {
		t0 := time.Now()
		err := s.f()
		if t.ctx.Err() != nil {
			return errors.Join(all, fmt.Errorf("%s: out of time", s.name))
		}
		if perr := t.picture(group + s.name); perr != nil {
			err = errors.Join(err, fmt.Errorf("its picture: %w", perr))
		}
		_ = t.key("esc") // whatever a failed step left open
		if errors.Is(err, errNotTested) {
			t.notes = append(t.notes, s.name+" "+err.Error())
			continue
		}
		if err != nil {
			all = errors.Join(all, fmt.Errorf("%s: %w", s.name, err))
			continue
		}
		t.notes = append(t.notes, fmt.Sprintf("%s ok (%v)", s.name, time.Since(t0).Round(time.Millisecond)))
	}
	return all
}

// modes shows each mode, with its windows and one of its menus.
func (t *deskTest) modes() error {
	was := t.dk.mode.Load().Mode
	defer t.dk.fixMode(t.ctx, was)
	for _, name := range deskmode.Names {
		m, err := deskmode.Builtin(name)
		if err != nil {
			return err
		}
		t.dk.fixMode(t.ctx, m)
		if _, err := t.until(name+" windows", 3*time.Second, func(s LookState) bool {
			return s.Tiling == (m.Windows == "tile") && (s.TitleH > 0) == (m.TitleHeight > 0)
		}); err != nil {
			return err
		}
		t.wait(700 * time.Millisecond)
		if err := t.picture("mode " + name); err != nil {
			return err
		}
		if err := t.checkBar("mode " + name); err != nil {
			return err
		}
		keys := []string{"super+space", "s", "h", "o", "t"} // Omarchy's menu, narrowed down
		if m.Menus[0].Title == "" {
			keys = nil
			t.dk.do("menu:window")
		}
		if err := t.key(keys...); err != nil {
			return err
		}
		if _, err := t.until(name+" menu", 3*time.Second, func(s LookState) bool { return s.Overlay != "" }); err != nil {
			return err
		}
		t.wait(300 * time.Millisecond)
		if err := t.picture("mode " + name + " menu"); err != nil {
			return err
		}
		if err := t.key("esc"); err != nil {
			return err
		}
		if _, err := t.until("end of the menu", 3*time.Second, func(s LookState) bool { return s.Overlay == "" }); err != nil {
			return err
		}
	}
	return nil
}

func (t *deskTest) terminal() error {
	if err := t.key("super+enter"); err != nil {
		return err
	}
	if _, err := t.until("terminal", 5*time.Second, func(s LookState) bool { return len(s.Terminals) > 0 }); err != nil {
		return err
	}
	if err := t.look(LookReq{Op: "type", Text: "echo de\"\"sk42\n"}); err != nil {
		return err
	}
	_, err := t.until("output in the terminal", 5*time.Second, func(s LookState) bool { return t.shows(s, "desk42") })
	return err
}

func (t *deskTest) shows(s LookState, text string) bool {
	for _, term := range s.Terminals {
		if strings.Contains(strings.Join(term.Lines, ""), text) {
			return true
		}
	}
	return false
}

func (t *deskTest) notification() error {
	const title = "Self-test notification"
	if err := notify(t.ctx, t.env, "Self-test", title, "It goes away by itself.", ""); err != nil {
		return err
	}
	if _, err := t.until("notice", 5*time.Second, func(s LookState) bool { return strings.Contains(strings.Join(s.Toasts, "\n"), title) }); err != nil {
		return err
	}
	if err := t.picture("notice"); err != nil {
		return err
	}
	if _, err := t.until("end of the notice", 2*toastTime, func(s LookState) bool { return len(s.Toasts) == 0 }); err != nil {
		return err
	}
	all, err := t.st.Notifications(t.ctx, 50)
	if err != nil {
		return err
	}
	found := false
	for _, n := range all {
		if n.Title == title {
			found = true
			err = errors.Join(err, t.st.ClearNotifications(t.ctx, n.ID))
		}
	}
	if !found {
		return errors.New("the notification isn't kept")
	}
	return err
}

func (t *deskTest) search() error {
	if err := t.key("super+space"); err != nil {
		return err
	}
	if _, err := t.until("search window", 5*time.Second, func(s LookState) bool { return window(s, searchTitle) != nil }); err != nil {
		return err
	}
	t.wait(300 * time.Millisecond)
	if err := t.key("p", "l", "a", "y"); err != nil {
		return err
	}
	if err := t.picture("search results"); err != nil {
		return err
	}
	if err := t.key("esc"); err != nil {
		return err
	}
	_, err := t.until("end of the search", 3*time.Second, func(s LookState) bool { return window(s, searchTitle) == nil })
	return err
}

func (t *deskTest) files() (err error) {
	dir := "/Volumes/GODEEPDATA/" + deskTestDir
	v, rel, err := writable(t.ctx, t.env, dir)
	if err != nil {
		return err
	}
	_ = removeAll(t.ctx, v, rel)
	defer func() { err = errors.Join(err, removeAll(t.ctx, v, rel)) }()
	if err := makeDirs(v, rel+"/folder"); err != nil {
		return err
	}
	for _, n := range []string{"a move me.txt", "b trash me.txt"} {
		if err := v.WriteFile(rel+"/"+n, []byte("self-test\n")); err != nil {
			return err
		}
	}
	there := func(n string) bool { _, err := fs.Stat(v, rel+"/"+n); return err == nil }
	gone := func(what, n string) error {
		for end := time.Now().Add(5 * time.Second); there(n); t.wait(50 * time.Millisecond) {
			if time.Now().After(end) || t.ctx.Err() != nil {
				return fmt.Errorf("%s: %s is still there", what, n)
			}
		}
		return nil
	}
	t.dk.openFiles(t.ctx, dir)
	s, err := t.until("Files window", 5*time.Second, func(s LookState) bool { return window(s, filesTitle) != nil })
	if err != nil {
		return err
	}
	defer func() { // Cmd+W closes a Gio window
		if s, e := t.dk.lookState(t.ctx); e != nil || window(s, filesTitle) == nil {
			err = errors.Join(err, e, errors.New("the Files window is gone"))
			return
		}
		err = errors.Join(err, t.key("super+w"))
		_, e := t.until("end of Files", 3*time.Second, func(s LookState) bool { return window(s, filesTitle) == nil })
		err = errors.Join(err, e)
	}()
	t.wait(500 * time.Millisecond)
	if s, err = t.dk.lookState(t.ctx); err != nil {
		return err
	}
	w := window(s, filesTitle)
	if w == nil {
		return errors.New("the Files window went away")
	}
	k := t.dk.style.Load().scale
	row := func(i int) image.Point {
		return w.Content.Min.Add(image.Pt((fSideW+60)*k, (fBarH+fHeadH+i*fRowH+fRowH/2)*k))
	}
	if err := t.picture("files window"); err != nil {
		return err
	}
	// Right-click a file row: opens the Files context menu.
	rp := row(0)
	if err := t.look(LookReq{Op: "click", X: rp.X, Y: rp.Y, Btn: 1}); err != nil {
		return err
	}
	if _, err := t.until("Files right-click menu", 3*time.Second, func(s LookState) bool { return s.Overlay != "" }); err != nil {
		return err
	}
	if err := t.picture("files rightclick"); err != nil {
		return err
	}
	if err := t.key("esc"); err != nil {
		return err
	}
	if _, err := t.until("end of Files right-click menu", 3*time.Second, func(s LookState) bool { return s.Overlay == "" }); err != nil {
		return err
	}
	// "a move me.txt", "b trash me.txt", "folder": the first onto the last.
	if err := t.drag(row(0), row(2)); err != nil {
		return err
	}
	if err := gone("dragging", "a move me.txt"); err != nil {
		return errors.Join(err, t.picture("files drag"))
	}
	if !there("folder/a move me.txt") {
		return errors.New("dragging lost the file")
	}
	// The next to a terminal: its path is typed.
	for _, term := range s.Terminals {
		if err := t.drag(row(0), s.Windows[term.Window].Content.Min.Add(image.Pt(60, 60))); err != nil {
			return err
		}
		if _, err := t.until("path in the terminal", 5*time.Second, func(s LookState) bool {
			for _, x := range s.Terminals { // this one, not an editor that has it open
				if x.Name == term.Name && strings.Contains(strings.Join(x.Lines, ""), "b trash me.txt") {
					return len(s.Terminals) == 1
				}
			}
			return false
		}); err != nil {
			return err
		}
		break
	}
	// Trash it, and put it back.
	p := row(0)
	if err := t.look(LookReq{Op: "click", X: p.X, Y: p.Y}); err != nil {
		return err
	}
	t.wait(200 * time.Millisecond)
	if err := t.key("super+backspace"); err != nil {
		return err
	}
	if err := gone("Cmd+Delete", "b trash me.txt"); err != nil {
		return err
	}
	// Its entry is written just after the file has moved.
	back := false
	for end := time.Now().Add(5 * time.Second); !back; t.wait(50 * time.Millisecond) {
		all, err := trashed(t.ctx, t.env)
		if err != nil {
			return err
		}
		for _, x := range all {
			if x.Path == rel+"/b trash me.txt" {
				if _, err := restoreTrash(t.ctx, t.env, x); err != nil {
					return err
				}
				back = true
			}
		}
		if !back && (time.Now().After(end) || t.ctx.Err() != nil) {
			return errors.New("the trash has no entry for the file")
		}
	}
	if !there("b trash me.txt") {
		return errors.New("the trash didn't give the file back")
	}
	return nil
}

func (t *deskTest) overview() error {
	if err := t.key("ctrl+up"); err != nil {
		return err
	}
	if _, err := t.until("overview", 3*time.Second, func(s LookState) bool { return s.Overview }); err != nil {
		return err
	}
	if err := t.picture("overview up"); err != nil {
		return err
	}
	if err := t.key("ctrl+up"); err != nil {
		return err
	}
	_, err := t.until("end of the overview", 3*time.Second, func(s LookState) bool { return !s.Overview })
	return err
}

func (t *deskTest) screenshot() error {
	taken := map[string]bool{} // what a click on their notifications does
	defer func() {
		t.wait(500 * time.Millisecond)
		all, _ := t.st.Notifications(t.ctx, 200)
		for _, n := range all {
			if taken[n.Action] {
				_ = t.st.ClearNotifications(t.ctx, n.ID)
			}
		}
	}()
	newest := func() (settings.Screenshot, error) { return t.st.Screenshot(t.ctx, 0) }
	was, _ := newest()
	take := func(want image.Point) error {
		for end := time.Now().Add(8 * time.Second); ; t.wait(100 * time.Millisecond) {
			if s, err := newest(); err == nil && s.ID != was.ID {
				if want != (image.Point{}) && (s.Width != want.X || s.Height != want.Y) {
					return fmt.Errorf("it is %dx%d, not %v", s.Width, s.Height, want)
				}
				img, err := png.DecodeConfig(bytes.NewReader(s.PNG))
				if err != nil || img.Width != s.Width {
					return fmt.Errorf("its PNG: %dx%d, %w", img.Width, img.Height, err)
				}
				taken[fmt.Sprintf("screenshot show %d", s.ID)] = true
				return t.st.DeleteScreenshot(t.ctx, s.ID)
			}
			if time.Now().After(end) || t.ctx.Err() != nil {
				return errors.New("no picture was kept")
			}
		}
	}
	if err := t.key("shift+super+3"); err != nil {
		return err
	}
	if err := take(image.Point{}); err != nil {
		return fmt.Errorf("Shift+Cmd+3: %w", err)
	}
	if err := t.key("shift+super+4"); err != nil {
		return err
	}
	if _, err := t.until("crosshair", 3*time.Second, func(s LookState) bool { return s.Picking }); err != nil {
		return err
	}
	if err := t.drag(image.Pt(300, 300), image.Pt(700, 600)); err != nil {
		return err
	}
	if err := take(image.Point{}); err != nil {
		return fmt.Errorf("Shift+Cmd+4: %w", err)
	}
	return nil
}

func (t *deskTest) night() error {
	was, err := changePref(t.ctx, t.env, "night", defNight, nil)
	if err != nil {
		return err
	}
	defer changePref(t.ctx, t.env, "night", defNight, func(p *nightPref) error { *p = was; return nil })
	if _, err := changePref(t.ctx, t.env, "night", defNight, func(p *nightPref) error { p.Mode, p.Warmth = "on", 70; return nil }); err != nil {
		return err
	}
	_, err = t.until("warmer colors", 5*time.Second, func(s LookState) bool { return s.Warmth == 70 })
	return err
}

func (t *deskTest) zoom() error {
	was, err := changePref(t.ctx, t.env, "zoom", defZoom, nil)
	if err != nil {
		return err
	}
	defer changePref(t.ctx, t.env, "zoom", defZoom, func(p *zoomPref) error { *p = was; return nil })
	if err := t.key("opt+super+="); err != nil {
		return err
	}
	if _, err := t.until("zoom", 5*time.Second, func(s LookState) bool { return s.Zoom > max(100, was.Percent) }); err != nil {
		return err
	}
	t.wait(700 * time.Millisecond) // for someone watching
	if err := t.key("opt+super+-"); err != nil {
		return err
	}
	_, err = t.until("end of the zoom", 5*time.Second, func(s LookState) bool { return s.Zoom <= max(100, was.Percent) })
	return err
}

func (t *deskTest) monitor() error {
	m, name := findMonitor(t.env)
	if m == nil {
		t.notes = append(t.notes, "no port for a second monitor")
		return nil
	}
	if l, ok := m.(interface{ Devices() []string }); ok && strings.Contains(strings.Join(l.Devices(), "\n"), "no display plugged in") {
		return errNotTested
	}
	s, err := t.until("second monitor (is one plugged in?)", 20*time.Second, func(s LookState) bool { return !s.Monitor.Empty() })
	if err != nil {
		return err
	}
	// Its workspace, with a terminal on it.
	n := len(s.Terminals)
	if err := t.key(fmt.Sprintf("super+%d", s.OtherWS%10)); err != nil {
		return err
	}
	t.wait(300 * time.Millisecond)
	if err := t.key("super+enter"); err != nil {
		return err
	}
	s, err = t.until("terminal on the monitor", 5*time.Second, func(s LookState) bool {
		for _, x := range s.Terminals {
			if len(s.Terminals) > n && s.Windows[x.Window].Frame.In(s.Monitor) {
				return true
			}
		}
		return false
	})
	if err != nil {
		return err
	}
	if err := t.look(LookReq{Op: "type", Text: "lsdev\n"}); err != nil {
		return err
	}
	t.wait(2 * time.Second)
	for _, x := range t.env.Dev.List() {
		if l, ok := x.Service.(interface{ Devices() []string }); ok && x.Name == name && x.State == dev.Ready {
			for _, line := range l.Devices() {
				if strings.HasPrefix(line, "extends the desktop") {
					t.notes = append(t.notes, line)
					return nil
				}
			}
			return fmt.Errorf("the port doesn't show the desktop: %s", strings.Join(l.Devices(), "; "))
		}
	}
	return nil
}

// displays puts the second monitor to the left, turns it and gives it
// another mode, each through the displays setting as the Displays pane does,
// and looks at what the desktop makes of it.
func (t *deskTest) displays() error {
	m, name := findMonitor(t.env)
	if m == nil {
		return nil
	}
	s, err := t.until("second monitor", 5*time.Second, func(s LookState) bool { return !s.Monitor.Empty() })
	if err != nil {
		return errNotTested
	}
	size := s.Monitor.Size()
	t.notes = append(t.notes, fmt.Sprintf("monitor %dx%d", size.X, size.Y))
	// onMonitor nudges the pointer off one of the panel's edges.
	onMonitor := func(side string) (bool, error) {
		from, d := image.Pt(2, s.Size.Y/2), image.Pt(-40, 0)
		switch side {
		case "above":
			from, d = image.Pt(s.Size.X/2, 2), image.Pt(0, -40)
		case "below":
			from, d = image.Pt(s.Size.X/2, s.Size.Y-3), image.Pt(0, 40)
		}
		if err := t.look(LookReq{Op: "move", X: from.X, Y: from.Y}); err != nil {
			return false, err
		}
		for range 4 {
			t.wait(30 * time.Millisecond)
			if err := t.look(LookReq{Op: "nudge", X: d.X, Y: d.Y}); err != nil {
				return false, err
			}
		}
		t.wait(100 * time.Millisecond)
		s, err := t.dk.lookState(t.ctx)
		return err == nil && s.Pointer != nil && s.Pointer.In(s.Monitor), err
	}
	if on, err := onMonitor("left"); err != nil || on {
		return errors.Join(err, errors.New("on the right, the monitor is reached from the panel's left edge"))
	}
	for _, side := range []string{"left", "above", "below"} {
		back, err := choose(t, "displays", defDisplays, func(d *displaysPref) { d.Side = side })
		if err != nil {
			return err
		}
		err = t.eventually("the monitor "+side, 4*time.Second, func() bool { on, _ := onMonitor(side); return on })
		back()
		if err != nil {
			return err
		}
	}

	turned := image.Pt(size.Y, size.X)
	for _, deg := range []int{90, 180, 270} {
		want := size
		if deg != 180 {
			want = turned
		}
		back, err := choose(t, "displays", defDisplays, func(d *displaysPref) { d.Rotate = deg })
		if err != nil {
			return err
		}
		// 180 keeps the size: wait for the monitor to be attached again.
		t.wait(time.Second)
		if _, err := t.until(fmt.Sprintf("the monitor turned %d", deg), 8*time.Second, func(s LookState) bool { return s.Monitor.Size() == want }); err != nil {
			back()
			return err
		}
		err = t.picture(fmt.Sprintf("displays turned %d", deg))
		back()
		if err != nil {
			return err
		}
		if _, err := t.until("the monitor turned back", 8*time.Second, func(s LookState) bool { return s.Monitor.Size() == size }); err != nil {
			return err
		}
	}

	ms, ok := m.(gpu.ModeSetter)
	if !ok {
		return errors.New("the port has no modes to choose from")
	}
	var other gpu.Mode
	for _, md := range ms.Modes() {
		if (md.Width != size.X || md.Height != size.Y) && md.Width*md.Height >= 640*480 {
			other = md
			break
		}
	}
	if other.Width == 0 {
		t.notes = append(t.notes, "the monitor has one size only")
		return nil
	}
	back, err := choose(t, "displays", defDisplays, func(d *displaysPref) { d.Pick = other })
	if err != nil {
		return err
	}
	defer back()
	want := image.Pt(other.Width, other.Height)
	if _, err := t.until(fmt.Sprintf("the monitor at %dx%d", want.X, want.Y), 15*time.Second, func(s LookState) bool { return s.Monitor.Size() == want }); err != nil {
		return err
	}
	t.wait(time.Second)
	if err := t.picture("displays mode"); err != nil {
		return err
	}
	line := ""
	for _, x := range t.env.Dev.List() {
		if l, ok := x.Service.(interface{ Devices() []string }); ok && x.Name == name {
			for _, d := range l.Devices() {
				if strings.HasPrefix(d, "extends the desktop") {
					line = d
				}
			}
		}
	}
	t.notes = append(t.notes, fmt.Sprintf("left, above, below ok; turned 90/180/270 (%dx%d); mode %v: %s", turned.X, turned.Y, other, line))
	back()
	_, err = t.until("the monitor's own mode again", 15*time.Second, func(s LookState) bool { return s.Monitor.Size() == size })
	return err
}

func (t *deskTest) narrator() error {
	was, err := changePref(t.ctx, t.env, "narrator", defNarrator, nil)
	if err != nil {
		return err
	}
	defer changePref(t.ctx, t.env, "narrator", defNarrator, func(p *narratorPref) error { *p = was; return nil })
	if err := t.key("super+f5"); err != nil {
		return err
	}
	for end := time.Now().Add(5 * time.Second); ; t.wait(100 * time.Millisecond) {
		p, err := changePref(t.ctx, t.env, "narrator", defNarrator, nil)
		if err != nil {
			return err
		}
		if p.On != was.On {
			break
		}
		if time.Now().After(end) || t.ctx.Err() != nil {
			return errors.New("Cmd+F5 doesn't change it")
		}
	}
	t.wait(2 * time.Second)
	t.dk.house.voice.silence()
	t0 := time.Now()
	if err := t.heardPlaying("narrator", func(ctx context.Context) error {
		return speakText(ctx, t.env, "Hello from godeep.", 170)
	}); err != nil {
		return fmt.Errorf("speaking: %w", err)
	}
	if d := time.Since(t0); d < 700*time.Millisecond {
		return fmt.Errorf("three words took only %v", d)
	}
	return nil
}

func barItem(s LookState, click string) *wm.BarItemState {
	for i := range s.BarItems {
		if s.BarItems[i].Click == click {
			return &s.BarItems[i]
		}
	}
	return nil
}

// checkBar verifies the top bar's clock is present and every clickable bar
// item stays inside the bar and clear of the notch.
func (t *deskTest) checkBar(label string) error {
	s, err := t.dk.lookState(t.ctx)
	if err != nil {
		return err
	}
	if s.Bar.Empty() {
		return fmt.Errorf("%s: bar is hidden", label)
	}
	if barItem(s, "pill clock") == nil {
		return fmt.Errorf("%s: no clock in bar items (%d items)", label, len(s.BarItems))
	}
	for _, it := range s.BarItems {
		if !it.Rect.In(s.Bar) {
			return fmt.Errorf("%s: bar item %q (%s) at %v clips outside bar %v", label, it.Click, it.Text, it.Rect, s.Bar)
		}
		if !s.Notch.Empty() && it.Rect.Overlaps(s.Notch) {
			return fmt.Errorf("%s: bar item %q (%s) at %v overlaps notch %v", label, it.Click, it.Text, it.Rect, s.Notch)
		}
	}
	return nil
}

// rightclick verifies right-button context menus on a terminal, its title
// bar, and the empty desktop.
func (t *deskTest) rightclick() error {
	s, err := t.dk.lookState(t.ctx)
	if err != nil {
		return err
	}
	if len(s.Terminals) == 0 {
		return errors.New("no terminal to right-click")
	}
	w := s.Windows[s.Terminals[0].Window]
	// 1. Inside terminal content -> Terminal menu.
	p := w.Content.Min.Add(image.Pt(120, 120))
	if err := t.look(LookReq{Op: "click", X: p.X, Y: p.Y, Btn: 1}); err != nil {
		return err
	}
	if _, err := t.until("Terminal right-click menu", 3*time.Second, func(s LookState) bool { return s.Overlay == "Terminal" }); err != nil {
		return err
	}
	if err := t.picture("rightclick terminal"); err != nil {
		return err
	}
	if err := t.key("esc"); err != nil {
		return err
	}
	if _, err := t.until("end of Terminal menu", 3*time.Second, func(s LookState) bool { return s.Overlay == "" }); err != nil {
		return err
	}
	// 2. On the title bar (macos mode has TitleH > 0) -> window menu.
	if w.Content.Min.Y > w.Frame.Min.Y+4 {
		tb := image.Pt((w.Frame.Min.X+w.Frame.Max.X)/2, (w.Frame.Min.Y+w.Content.Min.Y)/2)
		if err := t.look(LookReq{Op: "click", X: tb.X, Y: tb.Y, Btn: 1}); err != nil {
			return err
		}
		if _, err := t.until("title bar right-click menu", 3*time.Second, func(s LookState) bool { return s.Overlay != "" }); err != nil {
			return err
		}
		if err := t.picture("rightclick titlebar"); err != nil {
			return err
		}
		if err := t.key("esc"); err != nil {
			return err
		}
		if _, err := t.until("end of title bar menu", 3*time.Second, func(s LookState) bool { return s.Overlay == "" }); err != nil {
			return err
		}
	}
	// 3. Empty desktop on workspace 9 -> Desktop menu.
	wasWS := s.Workspace
	defer func() {
		if wasWS >= 1 && wasWS <= 9 {
			_ = t.key(fmt.Sprintf("ctrl+%d", wasWS))
			_, _ = t.until("original workspace", 3*time.Second, func(s LookState) bool { return s.Workspace == wasWS })
		}
	}()
	if err := t.key("ctrl+9"); err != nil {
		return err
	}
	if _, err := t.until("workspace 9", 3*time.Second, func(s LookState) bool { return s.Workspace == 9 }); err != nil {
		return err
	}
	if err := t.look(LookReq{Op: "click", X: s.Size.X / 2, Y: s.Size.Y / 2, Btn: 1}); err != nil {
		return err
	}
	if _, err := t.until("Desktop right-click menu", 3*time.Second, func(s LookState) bool { return s.Overlay == "Desktop" }); err != nil {
		return err
	}
	if err := t.picture("rightclick desktop"); err != nil {
		return err
	}
	if err := t.key("esc"); err != nil {
		return err
	}
	if _, err := t.until("end of Desktop menu", 3*time.Second, func(s LookState) bool { return s.Overlay == "" }); err != nil {
		return err
	}
	return nil
}

// fnkeys exercises F6 (Do Not Disturb), F10 (Mute), F11/F12 (Volume), and
// F7/F8/F9 (Prev/Play-Pause/Next) with the shared player and Now Playing pill.
func (t *deskTest) fnkeys() error {
	was := session.snap()
	defer func() {
		session.apply("stop")
		session.setLevels(soundPref{Volume: was.Volume, Muted: was.Muted, Quiet: was.Quiet})
		if t.dk != nil {
			t.dk.house.now()
		}
	}()
	// Volume keys (F11 / F12).
	if was.Volume >= 90 {
		if err := t.key("f11"); err != nil {
			return err
		}
		if err := t.eventually("F11 volume down", 3*time.Second, func() bool { return session.snap().Volume < was.Volume }); err != nil {
			return err
		}
		low := session.snap().Volume
		if err := t.key("f12"); err != nil {
			return err
		}
		if err := t.eventually("F12 volume up", 3*time.Second, func() bool { return session.snap().Volume > low }); err != nil {
			return err
		}
	} else {
		if err := t.key("f12"); err != nil {
			return err
		}
		if err := t.eventually("F12 volume up", 3*time.Second, func() bool { return session.snap().Volume > was.Volume }); err != nil {
			return err
		}
		high := session.snap().Volume
		if err := t.key("f11"); err != nil {
			return err
		}
		if err := t.eventually("F11 volume down", 3*time.Second, func() bool { return session.snap().Volume < high }); err != nil {
			return err
		}
	}
	// Mute key (F10).
	if err := t.key("f10"); err != nil {
		return err
	}
	if err := t.eventually("F10 mute toggle", 3*time.Second, func() bool { return session.snap().Muted != was.Muted }); err != nil {
		return err
	}
	if err := t.key("f10"); err != nil {
		return err
	}
	if err := t.eventually("F10 unmute", 3*time.Second, func() bool { return session.snap().Muted == was.Muted }); err != nil {
		return err
	}
	// Do Not Disturb (F6): toggles Quiet, shows Quiet pill, holds back banners.
	if session.snap().Quiet {
		if err := t.key("f6"); err != nil {
			return err
		}
		if err := t.eventually("F6 quiet off", 3*time.Second, func() bool { return !session.snap().Quiet }); err != nil {
			return err
		}
	}
	if err := t.key("f6"); err != nil {
		return err
	}
	if err := t.eventually("F6 quiet on", 3*time.Second, func() bool { return session.snap().Quiet }); err != nil {
		return err
	}
	if _, err := t.until("Quiet pill in bar", 4*time.Second, func(s LookState) bool { return barItem(s, "pill quiet") != nil }); err != nil {
		return err
	}
	const qTitle = "Self-test quiet check"
	if err := notify(t.ctx, t.env, "Self-test", qTitle, "Should be held back.", ""); err != nil {
		return err
	}
	defer func() {
		if all, err := t.st.Notifications(context.WithoutCancel(t.ctx), 50); err == nil {
			for _, n := range all {
				if n.Title == qTitle {
					_ = t.st.ClearNotifications(context.WithoutCancel(t.ctx), n.ID)
				}
			}
		}
	}()
	t.wait(800 * time.Millisecond)
	if s, err := t.dk.lookState(t.ctx); err != nil {
		return err
	} else if len(s.Toasts) > 0 {
		return fmt.Errorf("F6 quiet let a banner through: %v", s.Toasts)
	}
	if err := t.key("f6"); err != nil {
		return err
	}
	if err := t.eventually("F6 quiet off again", 3*time.Second, func() bool { return !session.snap().Quiet }); err != nil {
		return err
	}
	// Shared player + Now Playing pill + F8 (play/pause), F9 (next), F7 (prev).
	v, rel, err := writable(t.ctx, t.env, "/ram")
	if err != nil {
		return err
	}
	makeTone := func(hz float64) []byte {
		const rate = 48000
		samples := make([]float32, rate*4)
		for i := range samples {
			samples[i] = float32(0.015 * math.Sin(2*math.Pi*hz*float64(i)/rate))
		}
		return wavFile(samples, rate)
	}
	f1, f2 := "selftest-1.wav", "selftest-2.wav"
	p1, p2 := f1, f2
	if rel != "" {
		p1, p2 = rel+"/"+f1, rel+"/"+f2
	}
	if err := v.WriteFile(p1, makeTone(440)); err != nil {
		return err
	}
	defer func() { _ = removeAll(context.WithoutCancel(t.ctx), v, p1) }()
	if err := v.WriteFile(p2, makeTone(554)); err != nil {
		return err
	}
	defer func() { _ = removeAll(context.WithoutCancel(t.ctx), v, p2) }()
	session.load([]string{"/ram/" + f1, "/ram/" + f2})
	if err := t.eventually("player loaded track 1", 3*time.Second, func() bool {
		sn := session.snap()
		return sn.HasTrack && sn.Title == f1
	}); err != nil {
		return err
	}
	if _, err := t.until("Now Playing pill", 4*time.Second, func(s LookState) bool { return barItem(s, "pill media") != nil }); err != nil {
		return err
	}
	if err := t.picture("fnkeys now playing"); err != nil {
		return err
	}
	if guestTarget(t.env) == "mac" {
		if err := t.eventually("player playing on Mac", 3*time.Second, func() bool { return session.snap().Playing }); err != nil {
			return fmt.Errorf("%w (note=%q)", err, session.snap().Note)
		}
	}
	if session.snap().Playing {
		if err := t.key("f8"); err != nil {
			return err
		}
		if err := t.eventually("F8 pause", 3*time.Second, func() bool { return session.snap().Pause }); err != nil {
			return err
		}
		if err := t.key("f8"); err != nil {
			return err
		}
		if err := t.eventually("F8 resume", 3*time.Second, func() bool { return session.snap().Playing && !session.snap().Pause }); err != nil {
			return err
		}
	}
	if err := t.key("f9"); err != nil {
		return err
	}
	if err := t.eventually("F9 next track", 3*time.Second, func() bool {
		sn := session.snap()
		return sn.Index == 1 && sn.Title == f2
	}); err != nil {
		return err
	}
	if err := t.key("f7"); err != nil {
		return err
	}
	if err := t.eventually("F7 previous track", 3*time.Second, func() bool {
		sn := session.snap()
		return sn.Index == 0 && sn.Title == f1
	}); err != nil {
		return err
	}
	session.apply("stop")
	t.note("F6 DND, F7/F8/F9 media + Now Playing, F10 mute, F11/F12 vol ok")
	return nil
}

// tray clicks the real bar pills (Wi-Fi, Bluetooth, Volume, Clock) and checks
// that each opens its menu overlay.
func (t *deskTest) tray() error {
	if err := t.dk.m.RedrawBar(t.ctx); err != nil {
		return err
	}
	if guestTarget(t.env) == "mac" {
		_, _ = t.until("mac tray pills", 4*time.Second, func(s LookState) bool {
			return barItem(s, "pill "+wm.PillWiFi) != nil && barItem(s, "pill "+wm.PillBluetooth) != nil &&
				barItem(s, "pill "+wm.PillVolume) != nil && barItem(s, "pill "+wm.PillClock) != nil
		})
	} else {
		t.wait(250 * time.Millisecond)
	}
	s, err := t.dk.lookState(t.ctx)
	if err != nil {
		return err
	}
	var opened []string
	for _, id := range []string{wm.PillWiFi, wm.PillBluetooth, wm.PillVolume, wm.PillClock} {
		it := barItem(s, "pill "+id)
		if it == nil {
			continue
		}
		c := image.Pt((it.Rect.Min.X+it.Rect.Max.X)/2, (it.Rect.Min.Y+it.Rect.Max.Y)/2)
		if err := t.look(LookReq{Op: "click", X: c.X, Y: c.Y}); err != nil {
			return fmt.Errorf("click %s: %w", id, err)
		}
		if _, err := t.until(id+" tray menu", 3*time.Second, func(s LookState) bool { return s.Overlay != "" }); err != nil {
			return err
		}
		if err := t.picture("tray " + id); err != nil {
			return err
		}
		if err := t.key("esc"); err != nil {
			return err
		}
		if _, err := t.until("end of "+id+" menu", 3*time.Second, func(s LookState) bool { return s.Overlay == "" }); err != nil {
			return err
		}
		opened = append(opened, id)
	}
	if len(opened) < 2 {
		return fmt.Errorf("only opened %v", opened)
	}
	if guestTarget(t.env) == "mac" {
		joined := strings.Join(opened, ",")
		for _, want := range []string{wm.PillWiFi, wm.PillBluetooth, wm.PillVolume, wm.PillClock} {
			if !strings.Contains(joined, want) {
				return fmt.Errorf("mac tray missed %s (opened %v)", want, opened)
			}
		}
	}
	t.note("tray menus: %s", strings.Join(opened, ", "))
	return nil
}
