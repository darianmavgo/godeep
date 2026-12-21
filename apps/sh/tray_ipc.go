package sh

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"godeep/kernel/ipc"
	"godeep/kernel/proc"
	"godeep/kernel/wm"
)

func init() {
	builtins["tray"] = builtin{
		"tray set NAME LABEL [TOOLTIP...] | tray del NAME | tray list: manage custom top-bar tray pills",
		trayCmd,
	}
}

// startTrayIconPort publishes wm.TrayIconPort ("tray.icon") on dk.env.Ports
// while the desktop is running so any GoDeep program can register, update,
// list, or remove custom status pills in the top bar.
func (dk *desktop) startTrayIconPort(_ context.Context, tray *trayState) func() {
	if dk.env.Ports == nil {
		return func() {}
	}
	reg := tray.registry()
	port := ipc.NewPort[wm.TrayIconRequest, wm.TrayIconResponse](wm.TrayIconPort)
	unpub, err := dk.env.Ports.Publish(port)
	if err != nil {
		return func() {}
	}
	dk.parent.Go(func(pctx context.Context) {
		_ = port.Serve(pctx, func(_ context.Context, req wm.TrayIconRequest) (wm.TrayIconResponse, error) {
			resp, changed := reg.Handle(req)
			if changed {
				tray.applyCustom()
				_ = dk.m.RedrawBar(pctx)
				select {
				case dk.acts <- desktopAction{kind: "tray"}:
				default:
				}
			}
			return resp, nil
		})
	})
	return unpub
}

const trayUsage = `usage: tray set NAME LABEL [TOOLTIP...]
       tray del NAME
       tray list`

func trayCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) == 0 {
		return errors.New(trayUsage)
	}
	switch args[0] {
	case "set":
		if len(args) < 3 {
			return errors.New(trayUsage)
		}
		ic := wm.TrayIcon{
			Name:  args[1],
			Label: args[2],
		}
		if len(args) > 3 {
			ic.Tooltip = strings.Join(args[3:], " ")
		}
		return wm.SetTrayIcon(ctx, env.Ports, ic)
	case "del":
		if len(args) != 2 {
			return errors.New(trayUsage)
		}
		return wm.DelTrayIcon(ctx, env.Ports, args[1])
	case "list":
		if len(args) != 1 {
			return errors.New(trayUsage)
		}
		icons, err := wm.ListTrayIcons(ctx, env.Ports)
		if err != nil {
			return err
		}
		if len(icons) == 0 {
			fmt.Fprintln(env.out(), "(no custom tray pills)")
			return nil
		}
		w := table(env.out())
		for _, ic := range icons {
			fmt.Fprintf(w, "%s\t%s\t%s\n", ic.Name, ic.Label, ic.Tooltip)
		}
		return w.Flush()
	default:
		return errors.New(trayUsage)
	}
}
