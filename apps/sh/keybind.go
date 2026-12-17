package sh

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"godeep/apps/keybind"
	"godeep/kernel/proc"
	"godeep/kernel/wm"
)

func init() {
	builtins["keybind"] = builtin{keybind.Usage, keybindCmd}
}

func keybindCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	return keybind.Run(ctx, st, env.out(), args)
}

// refreshKeybindings loads the active keybind profile from godeep.db whenever
// the database has changed since the last check (using ChangeToken to avoid
// reopening SQLite on every tick).
func (dk *desktop) refreshKeybindings(ctx context.Context) {
	st, err := godeepDB(ctx, dk.env)
	if err != nil {
		return
	}
	tok := st.ChangeToken()
	if dk.kb.Load() != nil && tok == dk.kbTok {
		return
	}
	dk.kbTok = tok
	p, _, err := keybind.ActiveProfile(ctx, st)
	if err != nil {
		return
	}
	cp := p
	dk.kb.Store(&cp)
}

func (dk *desktop) windowContext(w *wm.Window) keybind.WindowContext {
	if w == nil {
		return keybind.WindowContext{}
	}
	title := w.TitleNow()
	low := strings.ToLower(title)
	isTerm := dk.isTermWindow(w)
	isBrowser := !isTerm && (strings.Contains(low, "gofar") || strings.Contains(low, "chrome") || strings.Contains(low, "browser"))
	return keybind.WindowContext{
		IsTerminal: isTerm,
		IsBrowser:  isBrowser,
		Class:      title,
		Title:      title,
	}
}

func (dk *desktop) cheatSheetTitle() string {
	if p := dk.kb.Load(); p != nil && p.Name != "" {
		return fmt.Sprintf("Keybindings — profile: %s (Super+K)", p.Name)
	}
	return "GoDeep + macOS Keybindings (Super+K)"
}

func (dk *desktop) cheatSheetLines() []string {
	if p := dk.kb.Load(); p != nil && len(p.Bindings) > 0 {
		return keyColumns(append(append(p.CheatSheetLines(), ""), omarchyCheatSheet...))
	}
	return keyColumns(omarchyCheatSheet)
}

// keyColumns turns the gap between a key and what it does into a tab, the
// menus' column mark. A line that goes on with the one before has no key.
func keyColumns(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l
		body := strings.TrimLeft(l, " ")
		if body == l {
			continue // a heading, or prose
		}
		if len(l)-len(body) > 8 {
			out[i] = " \t" + body
		} else if k := strings.Index(body, "  "); k > 0 {
			out[i] = body[:k] + "\t" + strings.TrimLeft(body[k:], " ")
		}
	}
	return out
}

func dispatchKeybindAction(act func(string, int, bool), action string) bool {
	action = strings.ToLower(strings.TrimSpace(action))
	if ws, ok := strings.CutPrefix(action, "workspace:"); ok {
		if n, err := strconv.Atoi(ws); err == nil && n >= 1 && n <= 10 {
			act("ws", n, false)
			return true
		}
	}
	if ws, ok := strings.CutPrefix(action, "move_ws:"); ok {
		if n, err := strconv.Atoi(ws); err == nil && n >= 1 && n <= 10 {
			act("move_ws", n, true)
			return true
		}
	}
	switch action {
	case "none", "":
		return true
	case "close", "close_app":
		act("close", 0, false)
	case "close_all":
		act("close_all", 0, false)
	case "quit_app", "quit_ask":
		act("quit_ask", 0, false)
	case "quit":
		act("quit", 0, false)
	case "halt":
		act("halt", 0, false)
	case "new_terminal", "new":
		act("new", 0, false)
	case "search", "files", "narrator", "mission", "settings":
		act(action, 0, false)
	case "screenshot":
		act("shot", 0, false)
	case "screenshot_region":
		act("shot", 2, false)
	case "screenshot_menu":
		act("shot_menu", 0, false)
	case "zoom_in":
		act("zoom", 1, false)
	case "zoom_out":
		act("zoom", -1, false)
	case "float":
		act("float", 0, false)
	case "fullscreen":
		act("fullscreen", 2, false)
	case "sticky":
		act("sticky", 0, false)
	case "split":
		act("split", 0, false)
	case "layout":
		act("layout", 0, false)
	case "gaps":
		act("gaps", 0, false)
	case "ratio_grow":
		act("ratio", 1, false)
	case "ratio_shrink":
		act("ratio", -1, false)
	case "focus_left":
		act("focus_dir", -1, false)
	case "focus_right":
		act("focus_dir", 1, false)
	case "focus_up":
		act("focus_dir_y", -1, false)
	case "focus_down":
		act("focus_dir_y", 1, false)
	case "swap_left":
		act("swap_dir", -1, false)
	case "swap_right":
		act("swap_dir", 1, false)
	case "swap_up":
		act("swap_dir_y", -1, false)
	case "swap_down":
		act("swap_dir_y", 1, false)
	case "menu":
		act("menu", 0, false)
	case "help":
		act("help", 0, false)
	default:
		return false
	}
	return true
}
