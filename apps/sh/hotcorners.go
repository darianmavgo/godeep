package sh

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"godeep/kernel/proc"
	"godeep/kernel/wm"
)

type hotCornerOption struct {
	action string
	label  string
}

var hotCornerOptions = []hotCornerOption{
	{"", "Off"},
	{"mission", "Mission Control"},
	{"app_expose", "App Exposé"},
	{"show_desktop", "Show Desktop"},
	{"control_center", "Control Center"},
	{"notif_center", "Notification Center"},
	{"search", "Spotlight"},
	{"sleep", "Put Display to Sleep"},
	{"new_terminal", "New Terminal"},
}

var defHotCorners = wm.HotCorners{}

func init() {
	builtins["hotcorners"] = builtin{
		"hotcorners [status | tl|tr|bl|br ACTION | reset]: configure macOS Hot Corners (stored in godeep.db)",
		hotCornersCmd,
	}
}

func hotCornerLabels() []string {
	out := make([]string, len(hotCornerOptions))
	for i, o := range hotCornerOptions {
		out[i] = o.label
	}
	return out
}

func hotCornerIndex(action string) int {
	for i, o := range hotCornerOptions {
		if o.action == action {
			return i
		}
	}
	return 0
}

func hotCornerLabel(action string) string {
	return hotCornerOptions[hotCornerIndex(action)].label
}

func parseHotCornerAction(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || s == "off" || s == "none" {
		return "", nil
	}
	if slices.ContainsFunc(hotCornerOptions, func(o hotCornerOption) bool { return o.action == s }) {
		return s, nil
	}
	return "", fmt.Errorf("unknown hot corner action %q (use: off, mission, app_expose, show_desktop, control_center, search, sleep, new_terminal)", s)
}

func hotCornersCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) == 0 || args[0] == "status" {
		hc, err := changePref(ctx, env, "hotcorners", defHotCorners, nil)
		if err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "hotcorners:\n  tl: %s\n  tr: %s\n  bl: %s\n  br: %s\n",
			hotCornerLabel(hc.TopLeft),
			hotCornerLabel(hc.TopRight),
			hotCornerLabel(hc.BottomLeft),
			hotCornerLabel(hc.BottomRight),
		)
		return nil
	}
	if args[0] == "reset" {
		_, err := changePref(ctx, env, "hotcorners", defHotCorners, func(hc *wm.HotCorners) error {
			*hc = defHotCorners
			return nil
		})
		return err
	}
	if len(args) != 2 {
		return fmt.Errorf("usage: hotcorners [status | tl|tr|bl|br ACTION | reset]")
	}
	act, err := parseHotCornerAction(args[1])
	if err != nil {
		return err
	}
	_, err = changePref(ctx, env, "hotcorners", defHotCorners, func(hc *wm.HotCorners) error {
		switch strings.ToLower(args[0]) {
		case "tl", "top_left", "topleft":
			hc.TopLeft = act
		case "tr", "top_right", "topright":
			hc.TopRight = act
		case "bl", "bottom_left", "bottomleft":
			hc.BottomLeft = act
		case "br", "bottom_right", "bottomright":
			hc.BottomRight = act
		default:
			return fmt.Errorf("unknown corner %q (use tl, tr, bl, br)", args[0])
		}
		return nil
	})
	return err
}

func (dk *desktop) syncHotCorners(ctx context.Context) {
	if dk.m == nil {
		return
	}
	hc := defHotCorners
	if st, err := godeepDB(ctx, dk.env); err == nil {
		hc = deskPref(ctx, st, "hotcorners", defHotCorners)
	}
	_ = dk.m.SetHotCorners(ctx, hc)
}
