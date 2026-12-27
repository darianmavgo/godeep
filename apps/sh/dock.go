package sh

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"godeep/kernel/proc"
	"godeep/kernel/wm"
)

// dockPref stores the user's macOS Dock configuration in godeep.db
// (namespace desktop.prefs, key "dock").
type dockPref struct {
	Enabled  bool     `json:"enabled"`
	AutoHide bool     `json:"autohide"`
	Side     string   `json:"side"` // "bottom", "left", "right"
	Size     int      `json:"size"` // 36..64 dp
	Pinned   []string `json:"pinned"`
}

var defDock = dockPref{
	Enabled:  true,
	AutoHide: false,
	Side:     "bottom",
	Size:     44,
	Pinned:   []string{"Files", "Terminal", "Gomium", "Edit", "Activity", "Settings"},
}

func (p dockPref) normalized() dockPref {
	switch p.Side {
	case "left", "right", "bottom":
	default:
		p.Side = "bottom"
	}
	if p.Size < 36 || p.Size > 64 {
		p.Size = defDock.Size
	}
	if p.Pinned == nil {
		p.Pinned = append([]string(nil), defDock.Pinned...)
	}
	return p
}

func init() {
	builtins["dock"] = builtin{
		"dock [status | on | off | autohide [on|off] | bottom|left|right | size N | pin APP | unpin APP | reset]: configure the macOS Dock (stored in godeep.db)",
		dockCmd,
	}
}

func dockCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) == 0 || args[0] == "status" {
		p, err := changePref(ctx, env, "dock", defDock, nil)
		if err != nil {
			return err
		}
		p = p.normalized()
		fmt.Fprintf(env.out(), "dock: enabled=%v autohide=%v side=%s size=%d pinned=%s\n",
			p.Enabled, p.AutoHide, p.Side, p.Size, strings.Join(p.Pinned, ", "))
		return nil
	}
	switch args[0] {
	case "on":
		_, err := changePref(ctx, env, "dock", defDock, func(p *dockPref) error { p.Enabled = true; return nil })
		return err
	case "off":
		_, err := changePref(ctx, env, "dock", defDock, func(p *dockPref) error { p.Enabled = false; return nil })
		return err
	case "autohide":
		_, err := changePref(ctx, env, "dock", defDock, func(p *dockPref) error {
			if len(args) < 2 {
				p.AutoHide = !p.AutoHide
			} else if args[1] == "on" || args[1] == "true" {
				p.AutoHide = true
			} else if args[1] == "off" || args[1] == "false" {
				p.AutoHide = false
			} else {
				return fmt.Errorf("usage: dock autohide [on|off]")
			}
			return nil
		})
		return err
	case "bottom", "left", "right":
		_, err := changePref(ctx, env, "dock", defDock, func(p *dockPref) error { p.Side = args[0]; return nil })
		return err
	case "size":
		if len(args) < 2 {
			return fmt.Errorf("usage: dock size 36..64")
		}
		n, err := strconv.Atoi(args[1])
		if err != nil || n < 36 || n > 64 {
			return fmt.Errorf("dock size must be 36..64")
		}
		_, err = changePref(ctx, env, "dock", defDock, func(p *dockPref) error { p.Size = n; return nil })
		return err
	case "pin":
		if len(args) < 2 {
			return fmt.Errorf("usage: dock pin APP")
		}
		name := strings.Join(args[1:], " ")
		if a := findApp(name); a != nil {
			name = a.name
		}
		_, err := changePref(ctx, env, "dock", defDock, func(p *dockPref) error {
			*p = p.normalized()
			if !slices.ContainsFunc(p.Pinned, func(s string) bool { return strings.EqualFold(s, name) }) {
				p.Pinned = append(p.Pinned, name)
			}
			return nil
		})
		return err
	case "unpin":
		if len(args) < 2 {
			return fmt.Errorf("usage: dock unpin APP")
		}
		name := strings.Join(args[1:], " ")
		_, err := changePref(ctx, env, "dock", defDock, func(p *dockPref) error {
			*p = p.normalized()
			p.Pinned = slices.DeleteFunc(p.Pinned, func(s string) bool { return strings.EqualFold(s, name) })
			return nil
		})
		return err
	case "reset":
		_, err := changePref(ctx, env, "dock", defDock, func(p *dockPref) error {
			*p = defDock
			p.Pinned = append([]string(nil), defDock.Pinned...)
			return nil
		})
		return err
	default:
		return fmt.Errorf("usage: dock [status | on | off | autohide [on|off] | bottom|left|right | size N | pin APP | unpin APP | reset]")
	}
}

// buildDockItems computes the DockConfig and ordered DockItems from user
// preferences, current desktop windows, and the active desktop mode.
// The Dock is disabled automatically in omarchy tiling mode.
func buildDockItems(pref dockPref, wins []wm.WindowState, modeName string) (wm.DockConfig, []wm.DockItem) {
	pref = pref.normalized()
	cfg := wm.DockConfig{
		Enabled:  pref.Enabled && modeName == "macos",
		AutoHide: pref.AutoHide,
		Side:     pref.Side,
		Size:     pref.Size,
	}
	if !cfg.Enabled {
		return cfg, nil
	}

	running := map[string]bool{}
	focused := map[string]bool{}
	var mruApps []string
	var minimized []wm.DockItem
	for i := len(wins) - 1; i >= 0; i-- {
		w := wins[i]
		name := appName(w.Title)
		if name == controlCenterTitle {
			continue
		}
		if !running[name] {
			running[name] = true
			mruApps = append(mruApps, name)
		}
		if w.Focused && w.Visible {
			focused[name] = true
		}
		if w.Hidden {
			label := w.Title
			if label == "" {
				label = name
			}
			minimized = append(minimized, wm.DockItem{
				App:     label,
				Running: true,
				Hidden:  true,
				Window:  w.Window,
			})
		}
	}

	var items []wm.DockItem
	seen := map[string]bool{}
	for _, name := range pref.Pinned {
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		items = append(items, wm.DockItem{
			App:     name,
			Running: running[name],
			Focused: focused[name],
		})
	}
	for _, name := range mruApps {
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		items = append(items, wm.DockItem{
			App:     name,
			Running: true,
			Focused: focused[name],
		})
	}
	items = append(items, minimized...)
	items = append(items, wm.DockItem{App: "Trash", Trash: true})
	return cfg, items
}

func (dk *desktop) syncDock(ctx context.Context) {
	if dk.m == nil {
		return
	}
	pref := defDock
	if st, err := godeepDB(ctx, dk.env); err == nil {
		pref = deskPref(ctx, st, "dock", defDock)
	}
	var wins []wm.WindowState
	if st, err := dk.m.Inspect(ctx); err == nil {
		wins = st.Windows
	}
	modeName := "macos"
	if lm := dk.mode.Load(); lm != nil {
		modeName = lm.Name
	}
	cfg, items := buildDockItems(pref, wins, modeName)
	_ = dk.m.SetDock(ctx, cfg, items)
}

func (dk *desktop) handleDockClick(ctx context.Context, item wm.DockItem, rightClick bool) {
	if rightClick {
		var menu []menuItem
		if item.Trash {
			menu = []menuItem{
				menuOf("Open Trash", "files:trash:"),
				menuRule(),
				menuOf("Toggle Auto-Hide", "run:dock autohide"),
				menuOf("Dock Settings…", "settings:desktop"),
			}
		} else if item.Window != nil {
			w := item.Window
			menu = []menuItem{
				menuOf("Restore", "restore"),
				menuOf("Close Window", "close_min"),
			}
			dk.popup(item.App, menu, func(act string) {
				if act == "restore" {
					_ = w.Raise(ctx)
				} else if act == "close_min" {
					w.AskClose()
				}
			})
			return
		} else {
			pref := defDock
			if st, err := godeepDB(ctx, dk.env); err == nil {
				pref = deskPref(ctx, st, "dock", defDock).normalized()
			}
			pinned := slices.ContainsFunc(pref.Pinned, func(s string) bool { return strings.EqualFold(s, item.App) })
			menu = append(menu, menuOf("Open "+item.App, "app:"+item.App))
			if item.Running {
				menu = append(menu, menuOf("Hide "+item.App, "hide:"+item.App))
				menu = append(menu, menuOf("Quit "+item.App, "quit:"+item.App))
			}
			menu = append(menu, menuRule())
			if pinned {
				menu = append(menu, menuOf("Remove from Dock", "unpin:"+item.App))
			} else {
				menu = append(menu, menuOf("Keep in Dock", "pin:"+item.App))
			}
			menu = append(menu, menuRule(), menuOf("Toggle Auto-Hide", "run:dock autohide"), menuOf("Dock Settings…", "settings:desktop"))
			appNameCopy := item.App
			dk.popup(item.App, menu, func(act string) {
				switch {
				case strings.HasPrefix(act, "hide:"):
					_ = dk.m.HideApp(ctx, appNameCopy)
				case strings.HasPrefix(act, "quit:"):
					dk.closeAll(ctx, appNameCopy)
				case strings.HasPrefix(act, "pin:"):
					dk.parent.Go(func(pctx context.Context) {
						_, _ = changePref(pctx, dk.env, "dock", defDock, func(p *dockPref) error {
							*p = p.normalized()
							if !slices.ContainsFunc(p.Pinned, func(s string) bool { return strings.EqualFold(s, appNameCopy) }) {
								p.Pinned = append(p.Pinned, appNameCopy)
							}
							return nil
						})
						dk.syncDock(pctx)
					})
				case strings.HasPrefix(act, "unpin:"):
					dk.parent.Go(func(pctx context.Context) {
						_, _ = changePref(pctx, dk.env, "dock", defDock, func(p *dockPref) error {
							*p = p.normalized()
							p.Pinned = slices.DeleteFunc(p.Pinned, func(s string) bool { return strings.EqualFold(s, appNameCopy) })
							return nil
						})
						dk.syncDock(pctx)
					})
				default:
					dk.do(act)
				}
			})
			return
		}
		dk.popup(item.App, menu, nil)
		return
	}

	switch {
	case item.Trash:
		dk.openFiles(ctx, "trash:")
	case item.Window != nil:
		_ = item.Window.Raise(ctx)
	case item.Running:
		_ = dk.m.FocusApp(ctx, item.App)
	default:
		if a := findApp(item.App); a != nil {
			a.open(ctx, dk)
		}
	}
}

func (dk *desktop) handleDockTrashDrop(ctx context.Context, paths []string) {
	dk.parent.Go(func(pctx context.Context) {
		moved := 0
		for _, p := range paths {
			if err := trashPath(pctx, dk.env, p); err != nil {
				dk.house.banner("Trash", err.Error())
				return
			}
			moved++
		}
		if moved > 0 {
			dk.house.banner("Trash", fmt.Sprintf("Moved %d item(s) to Trash", moved))
		}
	})
}
