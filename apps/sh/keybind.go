package sh

import (
	"context"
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

func (dk *desktop) windowContext(w *wm.Window) keybind.WindowContext {
	if w == nil {
		return keybind.WindowContext{}
	}
	title := w.TitleNow()
	low := strings.ToLower(title)
	isTerm := dk.isTermWindow(w)
	isBrowser := !isTerm && (strings.Contains(low, "gomium") || strings.Contains(low, "chrome") || strings.Contains(low, "browser"))
	return keybind.WindowContext{
		IsTerminal: isTerm,
		IsBrowser:  isBrowser,
		Class:      title,
		Title:      title,
	}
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
