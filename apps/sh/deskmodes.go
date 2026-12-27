package sh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"godeep/apps/deskmode"
	"godeep/apps/keybind"
	"godeep/kernel/input"
	"godeep/kernel/proc"
	"godeep/kernel/wm"
	"godeep/pkg/settings"
)

// The desktop's mode (apps/deskmode): how it is read from godeep.db and
// followed while the desktop runs, its keys, and the actions that keys,
// menus and the bar share.

func init() {
	builtins["mode"] = builtin{"mode [NAME | reset NAME]: how the desktop is organized: its bar, menus, keys and windows. Without NAME, the modes there are (macos, omarchy); they are rows in godeep.db (settings sql \"SELECT * FROM desktop_modes\"), and reset puts one back as it came", modeCmd}
}

func modeCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	if err := deskmode.Seed(ctx, st); err != nil {
		return err
	}
	switch {
	case len(args) == 0:
		all, err := deskmode.List(ctx, st)
		if err != nil {
			return err
		}
		cur := deskmode.Current(ctx, st)
		for _, m := range all {
			mark := " "
			if m.Name == cur {
				mark = "*"
			}
			fmt.Fprintf(env.out(), "%s %-10s %s\n", mark, m.Name, m.Description)
		}
		return nil
	case len(args) == 2 && args[0] == "reset":
		return deskmode.Reset(ctx, st, args[1])
	case len(args) == 1:
		m, err := deskmode.Switch(ctx, st, args[0])
		if err == nil {
			fmt.Fprintf(env.out(), "mode %s: %s\n", m.Name, m.Description)
		}
		return err
	}
	return errors.New("usage: mode [NAME | reset NAME]")
}

// liveMode is a mode in use, its keys ready to look up.
type liveMode struct {
	deskmode.Mode
	keys map[uint32]string // chord → action
	text string            // the mode as JSON, to notice a change
}

func chord(code uint16, mods byte) uint32 { return uint32(code)<<8 | uint32(mods) }

func chordOf(c keybind.Chord) uint32 {
	var mods byte
	for _, m := range []struct {
		on  bool
		bit byte
	}{{c.Super, input.ModLGUI}, {c.Ctrl, input.ModLCtrl}, {c.Alt, input.ModLAlt}, {c.Shift, input.ModLShift}} {
		if m.on {
			mods |= m.bit
		}
	}
	return chord(c.Code, mods)
}

func newLiveMode(m deskmode.Mode) *liveMode {
	l := &liveMode{Mode: m, keys: map[uint32]string{}}
	for _, k := range m.AllKeys() {
		if c, err := keybind.ParseCombo(k.Combo); err == nil && c.Code != 0 {
			l.keys[chordOf(c)] = k.Action
		}
	}
	b, _ := json.Marshal(m)
	l.text = string(b)
	return l
}

// modeKey is the action the mode has for e, or "".
func (dk *desktop) modeKey(e input.Event) string {
	a := dk.mode.Load().keys[chord(e.Code, heldKinds(e.Mods))]
	if a == "next_layout" && dk.layouts.Load() < 2 {
		return "" // nothing to switch to: the key is the app's
	}
	return a
}

// startMode loads the mode, the keybinding profile and the style's name
// before there is a compositor.
func (dk *desktop) startMode(ctx context.Context) {
	st, err := godeepDB(ctx, dk.env)
	if err != nil {
		st = nil
	} else {
		if err := deskmode.Seed(ctx, st); err != nil {
			dk.logf("modes: %v", err)
		}
		dk.look_.name = styleInUse(ctx, st)
		ap := deskPref(ctx, st, "appearance", defAppearance)
		if ap.check() != nil {
			ap = defAppearance
		}
		dk.look_.appear = ap
		dk.look_.wallPic = loadOverrideWallpaper(ctx, st, dk.look_.name, ap.Wallpaper)
		dropOldBar(ctx, st)
	}
	dk.setMode(dk.loadMode(ctx, st))
	dk.refresh(ctx)
	if dk.kb.Load() == nil {
		if p, ok := keybind.Builtin(dk.mode.Load().Profile); ok {
			dk.kb.Store(&p)
		}
	}
}

// dropOldBar removes the one bar there was before modes, if nobody edited it.
func dropOldBar(ctx context.Context, st *settings.Store) {
	docs, err := st.UIDocs(ctx)
	if err != nil {
		return
	}
	for _, d := range docs {
		if d.Name == "bar" && d.Source == settings.UIBuiltin {
			_ = st.DeleteUIDoc(ctx, d.Name)
		}
	}
}

func (dk *desktop) logf(f string, a ...any) {
	if dk.env.Log != nil {
		dk.env.Log.Printf("desktop: "+f, a...)
	}
}

// loadMode reads the mode in use; one that can't be used is the default.
func (dk *desktop) loadMode(ctx context.Context, st *settings.Store) deskmode.Mode {
	name := deskmode.Current(ctx, st)
	m, err := deskmode.Load(ctx, st, name)
	if err == nil {
		return m
	}
	dk.logf("%v; using %s as it came", err, deskmode.Default)
	m, err = deskmode.Builtin(deskmode.Default)
	if err != nil {
		panic(err) // the image's own; TestBuiltins
	}
	return m
}

// setMode takes m into use, and reports whether it is another one. The
// caller restyles.
func (dk *desktop) setMode(m deskmode.Mode) bool {
	l := newLiveMode(m)
	if old := dk.mode.Load(); old != nil && old.text == l.text {
		return false
	}
	dk.mode.Store(l)
	dk.styling.Lock()
	dk.look_.mode = &l.Mode
	dk.look_.gen++
	dk.styling.Unlock()
	return true
}

func styleInUse(ctx context.Context, st *settings.Store) string {
	name := defaultStyle
	var cur string
	if ok, err := st.Get(ctx, settings.DesktopStyle, "current", &cur); err == nil && ok && cur != "" {
		name = cur
	}
	return name
}

// refresh takes what changed in godeep.db since the last look: the
// keybinding profile, the mode and the style.
func (dk *desktop) refresh(ctx context.Context) {
	dk.follow.Lock()
	defer dk.follow.Unlock()
	st, err := godeepDB(ctx, dk.env)
	if err != nil {
		return
	}
	tok := st.ChangeToken()
	if dk.kb.Load() != nil && tok == dk.tok {
		return
	}
	dk.tok = tok
	if dk.fixed {
		return
	}
	if p, _, err := keybind.ActiveProfile(ctx, st); err == nil {
		dk.kb.Store(&p)
	}
	if dk.m == nil {
		return // starting: startMode has loaded the rest
	}
	changed := dk.setMode(dk.loadMode(ctx, st))
	styleChanged := false
	dk.styling.Lock()
	curName := dk.look_.name
	curAppear := dk.look_.appear
	dk.styling.Unlock()
	if name := styleInUse(ctx, st); name != curName {
		if sheet, as, err := desktopStyle(ctx, dk.env, name); err != nil {
			dk.logf("style %s: %v", name, err)
			dk.styling.Lock()
			dk.look_.name = name // said once
			dk.styling.Unlock()
		} else {
			dk.styling.Lock()
			dk.look_.sheet, dk.look_.assets, dk.look_.name = sheet, as, name
			dk.look_.gen++
			dk.styling.Unlock()
			curName = name
			styleChanged = true
			changed = true
		}
	}
	ap := deskPref(ctx, st, "appearance", defAppearance)
	if ap.check() != nil {
		ap = defAppearance
	}
	if ap != curAppear || (styleChanged && ap.Wallpaper != "") {
		pic := loadOverrideWallpaper(ctx, st, curName, ap.Wallpaper)
		dk.styling.Lock()
		dk.look_.appear = ap
		dk.look_.wallPic = pic
		dk.look_.gen++
		dk.styling.Unlock()
		changed = true
	}
	if changed {
		dk.showMode(ctx)
	}
}

func (dk *desktop) syncBarMenus(ctx context.Context) {
	if dk.m == nil {
		return
	}
	app := ""
	if w := dk.m.Focused(ctx); w != nil {
		app = appName(w.TitleNow())
	} else {
		app = appName("")
	}
	_ = dk.m.SetBarMenus(ctx, barMenusForApp(&dk.mode.Load().Mode, app))
}

// showMode brings windows and bar to the mode in use.
func (dk *desktop) showMode(ctx context.Context) {
	if dk.panel != nil {
		dk.restyle(ctx, dk.panel, dk.panel.Size())
	}
	dk.syncBarMenus(ctx)
	dk.syncDock(ctx)
	dk.syncHotCorners(ctx)
	select {
	case dk.barPoke <- struct{}{}:
	default:
	}
}

// fixMode puts the desktop in m and leaves it there whatever godeep.db says
// (self-tests).
func (dk *desktop) fixMode(ctx context.Context, m deskmode.Mode) {
	dk.follow.Lock()
	dk.fixed = true
	if p, ok := keybind.Builtin(m.Profile); ok {
		dk.kb.Store(&p)
	}
	dk.setMode(m)
	dk.follow.Unlock()
	dk.showMode(ctx)
}

func (dk *desktop) switchMode(ctx context.Context, name string) {
	dk.parent.Go(func(context.Context) {
		st, err := godeepDB(ctx, dk.env)
		if err == nil {
			_, err = deskmode.Switch(ctx, st, name)
		}
		if err != nil {
			dk.house.banner("Desktop Mode", err.Error())
			return
		}
		dk.refresh(ctx)
	})
}

func (dk *desktop) chooseStyle(ctx context.Context, name string) {
	dk.parent.Go(func(context.Context) {
		st, err := godeepDB(ctx, dk.env)
		if err == nil {
			err = st.Put(ctx, settings.DesktopStyle, "current", name)
		}
		if err != nil {
			dk.house.banner("Theme", err.Error())
			return
		}
		dk.refresh(ctx)
	})
}

// styleNames are the styles there are: built in and stored.
func styleNames(ctx context.Context, env Env) []string {
	st, _ := godeepDB(ctx, env)
	return styleNamesIn(ctx, st)
}

func styleNamesIn(ctx context.Context, st *settings.Store) []string {
	out := wm.StyleNames()
	if st != nil {
		if items, err := st.List(ctx, settings.DesktopStyles); err == nil {
			for _, it := range items {
				if !slices.Contains(out, it.Key) {
					out = append(out, it.Key)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

// actions without an argument, by the name keys, menus, bars and keybinding
// profiles use. docs/os/Modes.md lists them.
var plainActions = map[string]desktopAction{
	"":                  {kind: ""},
	"none":              {kind: ""},
	"close":             {kind: "close"},
	"close_app":         {kind: "quit_app"},
	"close_all":         {kind: "close_all"},
	"quit_app":          {kind: "quit_app"},
	"quit_app_now":      {kind: "quit_app_now"},
	"quit_ask":          {kind: "quit_ask"},
	"quit":              {kind: "quit"},
	"halt":              {kind: "halt"},
	"reboot":            {kind: "reboot"},
	"restart_ask":       {kind: "restart_ask"},
	"shutdown_ask":      {kind: "shutdown_ask"},
	"sleep":             {kind: "sleep"},
	"about":             {kind: "about"},
	"new_terminal":      {kind: "new"},
	"new":               {kind: "new"},
	"search":            {kind: "search"},
	"files":             {kind: "files"},
	"settings":          {kind: "settings"},
	"control_center":    {kind: "control_center"},
	"notif_center":      {kind: "notif_center"},
	"help":              {kind: "help"},
	"mission":           {kind: "mission"},
	"app_expose":        {kind: "app_expose"},
	"show_desktop":      {kind: "show_desktop"},
	"narrator":          {kind: "narrator"},
	"nightlight":        {kind: "nightlight"},
	"quiet":             {kind: "quiet"},
	"next_layout":       {kind: "next_layout"},
	"screenshot":        {kind: "shot"},
	"screenshot_region": {kind: "shot", arg: 2},
	"screenshot_menu":   {kind: "shot_menu"},
	"zoom_in":           {kind: "zoom", arg: 1},
	"zoom_out":          {kind: "zoom", arg: -1},
	"zoom_off":          {kind: "zoom"},
	"copy":              {kind: "copy"},
	"paste":             {kind: "paste"},
	"clip_history":      {kind: "clip_history"},
	"pip":               {kind: "pip"},
	"minimize":          {kind: "minimize"},
	"hide_others":       {kind: "hide_others"},
	"restore_all":       {kind: "restore_all"},
	"switch_next":       {kind: "switch", arg: 1},
	"switch_prev":       {kind: "switch", arg: -1},
	"cycle_app_next":    {kind: "cycle_app", arg: 1},
	"cycle_app_prev":    {kind: "cycle_app", arg: -1},
	"cycle_next":        {kind: "cycle", arg: 1},
	"cycle_prev":        {kind: "cycle", arg: -1},
	"fullscreen":        {kind: "fullscreen", arg: 2},
	"maximize":          {kind: "fullscreen", arg: 1},
	"tile_left":         {kind: "tile_left"},
	"tile_right":        {kind: "tile_right"},
	"tile_top_half":     {kind: "tile_top_half"},
	"tile_bottom_half":  {kind: "tile_bottom_half"},
	"tile_top_left":     {kind: "tile_top_left"},
	"tile_top_right":    {kind: "tile_top_right"},
	"tile_bottom_left":  {kind: "tile_bottom_left"},
	"tile_bottom_right": {kind: "tile_bottom_right"},
	"tile_top":          {kind: "tile_top"},
	"tile_center":       {kind: "tile_center"},
	"tile_restore":      {kind: "tile_restore"},
	"force_quit":        {kind: "force_quit"},
	"activity":          {kind: "activity"},
	"float":             {kind: "float"},
	"sticky":            {kind: "sticky"},
	"split":             {kind: "split"},
	"layout":            {kind: "layout"},
	"gaps":              {kind: "gaps"},
	"toggle_bar":        {kind: "bar"},
	"ratio_grow":        {kind: "ratio", arg: 1},
	"ratio_shrink":      {kind: "ratio", arg: -1},
	"focus_left":        {kind: "focus_dir", arg: -1},
	"focus_right":       {kind: "focus_dir", arg: 1},
	"focus_up":          {kind: "focus_dir_y", arg: -1},
	"focus_down":        {kind: "focus_dir_y", arg: 1},
	"swap_left":         {kind: "swap_dir", arg: -1},
	"swap_right":        {kind: "swap_dir", arg: 1},
	"swap_up":           {kind: "swap_dir_y", arg: -1},
	"swap_down":         {kind: "swap_dir_y", arg: 1},
	"workspace_next":    {kind: "step_ws", arg: 1},
	"workspace_prev":    {kind: "step_ws", arg: -1},
	"workspace_last":    {kind: "step_ws"},
}

// parseAction reads an action: a plain one, or NAME:ARGUMENT.
func parseAction(s string) (desktopAction, error) {
	s = strings.TrimSpace(s)
	if a, ok := plainActions[strings.ToLower(s)]; ok {
		return a, nil
	}
	what, arg, ok := strings.Cut(s, ":")
	if !ok || arg == "" {
		return desktopAction{}, fmt.Errorf("no desktop action %q", s)
	}
	number := func(kind string, from, to int, flag bool) (desktopAction, error) {
		n, err := strconv.Atoi(arg)
		if err != nil || n < from || n > to {
			return desktopAction{}, fmt.Errorf("%s: want a number from %d to %d", s, from, to)
		}
		return desktopAction{kind: kind, arg: n, flag: flag}, nil
	}
	switch what = strings.ToLower(what); what {
	case "workspace":
		return number("ws", 1, 10, false)
	case "move_ws": // and go there with it
		return number("move_ws", 1, 10, true)
	case "send_ws":
		return number("move_ws", 1, 10, false)
	case "window": // of the open menu's list
		return number("window", 0, 1000, false)
	case "app":
		if findApp(arg) == nil {
			return desktopAction{}, fmt.Errorf("%s: no such app", s)
		}
	case "key":
		if _, err := keybind.ParseCombo(arg); err != nil {
			return desktopAction{}, fmt.Errorf("%s: %w", s, err)
		}
	case "menu", "run", "files", "settings", "mode", "style":
	default:
		return desktopAction{}, fmt.Errorf("no desktop action %q", s)
	}
	return desktopAction{kind: what, name: arg}, nil
}

// do hands an action to the desktop's main loop. It never waits, so the
// compositor may call it.
func (dk *desktop) do(action string) {
	a, err := parseAction(action)
	if err != nil {
		dk.logf("%v", err)
		return
	}
	if a.kind == "" {
		return
	}
	select {
	case dk.acts <- a:
	default:
	}
}

// press is a key combination as if the keyboard sent it: to the mode's keys
// if it is one of them, else to the focused window.
func (dk *desktop) press(combo string) {
	c, err := keybind.ParseCombo(combo)
	if err != nil {
		return
	}
	id := chordOf(c)
	e := input.Event{Kind: input.KeyDown, Code: uint16(id >> 8), Mods: byte(id), Time: time.Now()}
	dk.m.Input(e)
	e.Kind = input.KeyUp
	dk.m.Input(e)
}

const terminalApp = "Terminal"

// appName is the app a window's title belongs to; the empty desktop is
// Files's, as it is Finder's on macOS.
func appName(title string) string {
	if title == "" {
		return filesTitle
	}
	if n, ok := strings.CutPrefix(title, "term"); ok {
		n, _, _ = strings.Cut(n, " ")
		if _, err := strconv.Atoi(n); err == nil {
			return terminalApp
		}
	}
	if strings.Contains(strings.ToLower(title), "gomium") {
		return "Gomium"
	}
	for _, sep := range []string{" · ", " — ", ": "} {
		title, _, _ = strings.Cut(title, sep)
	}
	if strings.HasPrefix(title, "gio") {
		return "Gio Demo"
	}
	return title
}

// frontApp is the app that has the keyboard, and how many windows it has.
func (dk *desktop) frontApp(ctx context.Context) (string, int) {
	w := dk.m.Focused(ctx)
	if w == nil {
		return "", 0
	}
	app := appName(w.TitleNow())
	return app, len(dk.windowsOf(ctx, app))
}

// windowsOf are an app's windows ("": every window), bottom to top.
func (dk *desktop) windowsOf(ctx context.Context, app string) []*wm.Window {
	s, err := dk.m.Inspect(ctx)
	if err != nil {
		return nil
	}
	var out []*wm.Window
	for _, w := range s.Windows {
		if app == "" || appName(w.Title) == app {
			out = append(out, w.Window)
		}
	}
	return out
}

// closeAll closes an app's windows ("": every window).
func (dk *desktop) closeAll(ctx context.Context, app string) {
	for _, w := range dk.windowsOf(ctx, app) {
		dk.mu.Lock()
		t := dk.terms[w]
		dk.mu.Unlock()
		if t != nil {
			t.sh.Kill()
		} else {
			w.AskClose()
		}
	}
}
