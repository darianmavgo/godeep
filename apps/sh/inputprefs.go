package sh

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"godeep/kernel/input"
	"godeep/kernel/proc"
	"godeep/kernel/wm"
	"godeep/pkg/settings"
)

// How the keyboard, the trackpad and the mouse behave: desktop.prefs keys
// keyboard and pointer. The commands write them, the housekeeper hands
// them to the drivers (input.Tuner) and the compositor.

type keyboardPref struct {
	Layouts []string `json:"layouts"`        // the first is in use; Ctrl+Space goes to the next
	Delay   int      `json:"delay"`          // ms until a held key repeats; 0: never
	Rate    int      `json:"rate"`           // ms between repeats
	Caps    string   `json:"caps,omitempty"` // input.CapsKeys
}

type pointerPref struct {
	Speed  int `json:"speed"`  // percent
	Scroll int `json:"scroll"` // percent
	// Natural: the content follows the fingers. Until 2026-12-22 the key
	// was "natural", on by default, and stored by every change to another
	// pointer setting: it is no longer read, so those rows get the new
	// default too.
	Natural bool `json:"natural_scroll"`
	Tap     bool `json:"tap"`
}

// Defaults: the wheel away from you scrolls up (as on Windows and Linux),
// tap-to-click on.
var (
	defKeyboard = keyboardPref{Layouts: []string{"us"}, Delay: 500, Rate: 33, Caps: "caps"}
	defPointer  = pointerPref{Speed: 100, Scroll: 100, Tap: true}
)

// check refuses what the drivers can't do.
func (k keyboardPref) check() error {
	if len(k.Layouts) == 0 {
		return errors.New("a keyboard needs a layout")
	}
	for _, l := range k.Layouts {
		if input.Layouts[l] == nil {
			return fmt.Errorf("no layout %q (have: %s)", l, strings.Join(input.LayoutNames(), ", "))
		}
	}
	if k.Delay != 0 && (k.Delay < 100 || k.Delay > 3000) || k.Rate < 10 || k.Rate > 1000 {
		return errors.New("a repeat starts after 100 to 3000 ms and comes every 10 to 1000 ms")
	}
	if !slices.Contains(input.CapsKeys, k.Caps) {
		return fmt.Errorf("Caps Lock can be %s", strings.Join(input.CapsKeys, ", "))
	}
	return nil
}

func (p pointerPref) check() error {
	if p.Speed < 10 || p.Speed > 400 || p.Scroll < 10 || p.Scroll > 400 {
		return errors.New("a speed is 10 to 400 percent")
	}
	return nil
}

// tuning is what the drivers get.
func tuning(k keyboardPref, p pointerPref) *input.Tuning {
	if k.check() != nil {
		k = defKeyboard
	}
	t := &input.Tuning{Layout: input.Layouts[k.Layouts[0]], CapsLock: k.Caps, TapToClick: p.Tap,
		RepeatDelay: time.Duration(k.Delay) * time.Millisecond, RepeatRate: time.Duration(k.Rate) * time.Millisecond}
	if k.Delay == 0 {
		t.RepeatDelay = -1
	}
	return t
}

// direction is the scroll direction's name.
func (p pointerPref) direction() string {
	if p.Natural {
		return "natural"
	}
	return "standard"
}

func (p pointerPref) tuning() wm.PointerTuning {
	return wm.PointerTuning{Speed: p.Speed, Scroll: p.Scroll, Natural: p.Natural, NoTapToClick: !p.Tap}
}

// tuneInput hands t to every keyboard and trackpad there is.
func tuneInput(env Env, t *input.Tuning) (names []string) {
	if env.Dev == nil {
		return nil
	}
	for _, s := range env.Dev.List() {
		if d, ok := s.Service.(input.Tuner); ok {
			d.Tune(t)
			names = append(names, s.Name)
		}
	}
	return names
}

func inputPrefs(ctx context.Context, st *settings.Store) (keyboardPref, pointerPref) {
	return deskPref(ctx, st, "keyboard", defKeyboard), deskPref(ctx, st, "pointer", defPointer)
}

const kbdUsage = `usage: kbd                     the keyboards and how they are set
       kbd LAYOUT...           the layouts; the first is in use, Ctrl+Space goes to the next
       kbd repeat DELAY RATE   in ms: a held key repeats after DELAY, every RATE (500 33)
       kbd repeat off
       kbd caps KEY            what Caps Lock is: caps, ctrl, esc, cmd, none`

// kbd shows or changes how every keyboard behaves.
func kbd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	k, err := changePref(ctx, env, "keyboard", defKeyboard, keyboardChange(args))
	if err != nil {
		return err
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	names := tuneInput(env, tuning(k, deskPref(ctx, st, "pointer", defPointer)))
	w := table(env.out())
	fmt.Fprintf(w, "keyboards\t%s\n", orDash(strings.Join(names, ", ")))
	fmt.Fprintf(w, "layouts\t%s (have: %s)\n", strings.Join(k.Layouts, ", "), strings.Join(input.LayoutNames(), ", "))
	if k.Delay == 0 {
		fmt.Fprintf(w, "repeat\toff\n")
	} else {
		fmt.Fprintf(w, "repeat\tafter %d ms, every %d ms\n", k.Delay, k.Rate)
	}
	fmt.Fprintf(w, "Caps Lock\t%s\n", k.Caps)
	return w.Flush()
}

func keyboardChange(args []string) func(*keyboardPref) error {
	if len(args) == 0 {
		return nil
	}
	return func(k *keyboardPref) error {
		switch {
		case args[0] == "caps" && len(args) == 2:
			k.Caps = args[1]
		case args[0] == "repeat" && len(args) == 2 && args[1] == "off":
			k.Delay = 0
		case args[0] == "repeat" && len(args) == 3:
			d, err1 := strconv.Atoi(args[1])
			r, err2 := strconv.Atoi(args[2])
			if err1 != nil || err2 != nil || d == 0 {
				return errors.New(kbdUsage)
			}
			k.Delay, k.Rate = d, r
		case args[0] == "caps" || args[0] == "repeat" || strings.HasPrefix(args[0], "-"):
			return errors.New(kbdUsage)
		default:
			k.Layouts = args
		}
		return k.check()
	}
}

// nextLayout puts the second layout first.
func (k *keyboardPref) next() error {
	if len(k.Layouts) > 1 {
		k.Layouts = append(slices.Clone(k.Layouts[1:]), k.Layouts[0])
	}
	return nil
}

func init() {
	builtins["mouse"] = builtin{"mouse [speed PERCENT | scroll PERCENT | direction standard|natural | tap on|off]: the trackpad and the mouse: pointer and scroll speed, scroll direction, tap to click", mouseCmd}
}

func mouseCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	var change func(*pointerPref) error
	if len(args) > 0 {
		change = func(p *pointerPref) error {
			if len(args) != 2 {
				return errors.New("usage: mouse [speed PERCENT | scroll PERCENT | direction standard|natural | tap on|off]")
			}
			switch args[0] {
			case "speed", "scroll":
				n, err := strconv.Atoi(strings.TrimSuffix(args[1], "%"))
				if err != nil {
					return fmt.Errorf("%q isn't a percentage", args[1])
				}
				if args[0] == "speed" {
					p.Speed = n
				} else {
					p.Scroll = n
				}
			case "direction":
				if args[1] != "standard" && args[1] != "natural" {
					return fmt.Errorf("the direction is standard or natural, not %q", args[1])
				}
				p.Natural = args[1] == "natural"
			case "natural", "tap":
				on, err := onOff(args[1])
				if err != nil {
					return err
				}
				if args[0] == "tap" {
					p.Tap = on
				} else {
					p.Natural = on
				}
			default:
				return fmt.Errorf("no setting %q", args[0])
			}
			return p.check()
		}
	}
	p, err := changePref(ctx, env, "pointer", defPointer, change)
	if err != nil {
		return err
	}
	w := table(env.out())
	fmt.Fprintf(w, "pointer speed\t%d%%\nscroll speed\t%d%%\nscroll direction\t%s\ntap to click\t%s\n", p.Speed, p.Scroll, p.direction(), onOffWord(p.Tap))
	return w.Flush()
}

func onOff(s string) (bool, error) {
	switch s {
	case "on":
		return true, nil
	case "off":
		return false, nil
	}
	return false, fmt.Errorf("%q isn't on or off", s)
}

func onOffWord(on bool) string {
	if on {
		return "on"
	}
	return "off"
}
