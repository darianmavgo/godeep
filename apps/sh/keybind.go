package sh

import (
	"context"
	"strings"

	"godeep/apps/keybind"
	"godeep/kernel/input"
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

func (dk *desktop) windowContext(w *wm.Window) keybind.WindowContext {
	if w == nil {
		return keybind.WindowContext{}
	}
	title := w.TitleNow()
	low := strings.ToLower(title)
	isTerm := dk.isTermWindow(w)
	isBrowser := !isTerm && (strings.Contains(low, "gomium") || strings.Contains(low, "chrome") || strings.Contains(low, "browser") || strings.Contains(low, "incognito"))
	return keybind.WindowContext{
		IsTerminal: isTerm,
		IsBrowser:  isBrowser,
		Class:      title,
		Title:      title,
	}
}

// superKey resolves a Super/Command key event against browser conventions and
// the active keybinding profile. handled=true means the desktop consumes the
// event (running action on KeyDown if non-empty); handled=false with
// action="pass" passes the event straight to the focused window.
func (dk *desktop) superKey(e input.Event, wctx keybind.WindowContext) (action string, handled bool) {
	// In a browser, Super+L focuses the omnibar, Super+W closes the active tab
	// (Gomium handles both), and Super+Q closes the entire browser, in every
	// desktop mode.
	if wctx.IsBrowser && heldKinds(e.Mods) == input.ModLGUI {
		switch e.Code {
		case 0x0f: // L
			return "pass", false
		case 0x1a: // W
			return "pass", false
		case 0x14: // Q
			return "quit_app", true
		}
	}
	if prof := dk.kb.Load(); prof != nil {
		if m, ok := prof.Lookup(e, wctx); ok {
			if m.HasSend {
				// Let non-terminal GUI apps (Gomium, Doc, etc.) receive the shortcut directly.
				if wctx.IsTerminal {
					return "", true
				}
				return "pass", false
			}
			if elsewhere := m.Action == "none" && m.Rule.Action != "none" && m.Rule.FallbackAction != "none"; !elsewhere {
				return m.Action, true
			} // a rule for another app: the mode's key
		}
	}
	return "", false
}

func (dk *desktop) cheatSheetTitle() string {
	return dk.mode.Load().Label + " Keyboard Shortcuts"
}

// cheatSheetLines are the mode's keys by group, then the keybinding
// profile's for browsers.
func (dk *desktop) cheatSheetLines() []string {
	m := dk.mode.Load()
	var out []string
	group := ""
	for _, k := range m.Keys {
		if k.Group != group {
			if group != "" {
				out = append(out, "")
			}
			group = k.Group
			out = append(out, group+":")
		}
		out = append(out, "  "+m.Keycap(k.Combo)+"\t"+k.Label)
	}
	p := dk.kb.Load()
	if p == nil {
		return out
	}
	head := false
	for _, r := range p.Bindings {
		if r.When != "browser" || r.Send == "" {
			continue
		}
		if !head {
			out, head = append(out, "", "Browser (profile "+p.Name+"):"), true
		}
		what, _, _ := strings.Cut(r.Description, " (browser)")
		out = append(out, "  "+m.Keycap(r.Combo)+"\t"+what)
	}
	return out
}
