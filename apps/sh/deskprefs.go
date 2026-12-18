package sh

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"godeep/kernel/gpu"
	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

// The desktop's choices that aren't its style: night color, the magnifier,
// the narrator, sound and the second monitor. Each is one JSON value in
// godeep.db's namespace desktop.prefs; commands and keys only write them
// there, and the desktop's housekeeper (deskhouse.go) applies what changed.

type nightPref struct {
	Mode   string `json:"mode"`   // off, on, auto (by From and To)
	Warmth int    `json:"warmth"` // 1..100
	From   string `json:"from"`   // 22:00
	To     string `json:"to"`
}

type zoomPref struct {
	Percent int `json:"percent"` // 100: off
}

type narratorPref struct {
	On   bool `json:"on"`
	Rate int  `json:"rate"` // words a minute
}

type soundPref struct {
	Volume int  `json:"volume"`
	Muted  bool `json:"muted"`
	Quiet  bool `json:"quiet"`
}

type displaysPref struct {
	Mode   string   `json:"mode"`             // extend, mirror
	Side   string   `json:"side,omitempty"`   // of the second monitor: right, left, above, below
	Rotate int      `json:"rotate,omitempty"` // the second monitor, degrees clockwise
	Pick   gpu.Mode `json:"resolution"`       // of the second monitor; zero: its best
	Scale  int      `json:"scale,omitempty"`  // pixels per point; 0: what suits the display
	Text   int      `json:"text,omitempty"`   // percent
}

func (d displaysPref) check() error {
	switch {
	case d.Mode != "extend" && d.Mode != "mirror":
		return errors.New("a second monitor can extend or mirror")
	case !slices.Contains([]string{"right", "left", "above", "below"}, d.Side):
		return errors.New("the second monitor is to the right, left, above or below")
	case d.Rotate != 0 && d.Rotate != 90 && d.Rotate != 180 && d.Rotate != 270:
		return errors.New("a monitor turns by 0, 90, 180 or 270 degrees")
	case d.Scale < 0 || d.Scale > 4:
		return errors.New("a scale is 1 to 4, or auto")
	case d.Text < 70 || d.Text > 200:
		return errors.New("the text size is 70 to 200 percent")
	}
	return nil
}

var (
	defNight    = nightPref{Mode: "off", Warmth: 60, From: "22:00", To: "07:00"}
	defZoom     = zoomPref{Percent: 100}
	defNarrator = narratorPref{Rate: 170}
	defDisplays = displaysPref{Mode: "extend", Side: "right", Text: 100}
)

// deskPref reads a choice; what isn't stored, or can't be read, is def's.
func deskPref[T any](ctx context.Context, st *settings.Store, key string, def T) T {
	v := def
	if ok, err := st.Get(ctx, settings.DesktopPrefs, key, &v); err != nil || !ok {
		return def
	}
	return v
}

// changePref reads a choice, changes it and writes it back.
func changePref[T any](ctx context.Context, env Env, key string, def T, change func(*T) error) (T, error) {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return def, err
	}
	v := deskPref(ctx, st, key, def)
	if change == nil {
		return v, nil
	}
	if err := change(&v); err != nil {
		return v, err
	}
	return v, st.Put(ctx, settings.DesktopPrefs, key, v)
}

// clockMinutes reads "22:00" as minutes since midnight.
func clockMinutes(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, fmt.Errorf("%q isn't a time like 22:00", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// warmthAt is how warm the screen is at now (0: not).
func (n nightPref) warmthAt(now time.Time) int {
	switch n.Mode {
	case "on":
		return n.Warmth
	case "auto":
		from, err1 := clockMinutes(n.From)
		to, err2 := clockMinutes(n.To)
		if err1 != nil || err2 != nil {
			return 0
		}
		m := now.Hour()*60 + now.Minute()
		in := m >= from && m < to
		if from > to { // over midnight
			in = m >= from || m < to
		}
		if in {
			return n.Warmth
		}
	}
	return 0
}

func (n nightPref) String() string {
	switch n.Mode {
	case "on":
		return fmt.Sprintf("night color on, warmth %d", n.Warmth)
	case "auto":
		return fmt.Sprintf("night color from %s to %s, warmth %d", n.From, n.To, n.Warmth)
	}
	return "night color off"
}

func init() {
	builtins["night"] = builtin{"night [on | off | auto [FROM TO] | WARMTH]: night color, less blue light; WARMTH is 1 to 100, auto goes by the clock (22:00 07:00)", nightCmd}
	builtins["zoom"] = builtin{"zoom [PERCENT | in | out | off]: magnify the screen around the pointer (100 to 800; Opt+Cmd+= and Opt+Cmd+-)", zoomCmd}
	builtins["displays"] = builtin{"displays [extend | mirror | side right|left|above|below | rotate DEGREES | mode WxH[@HZ]|best | scale N|auto | text PERCENT]: the screens, where a second monitor stands, and how large things are", displaysCmd}
}

func nightCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	var change func(*nightPref) error
	if len(args) > 0 {
		change = func(n *nightPref) error { return n.set(args) }
	}
	n, err := changePref(ctx, env, "night", defNight, change)
	if err == nil {
		fmt.Fprintln(env.out(), n)
	}
	return err
}

func (n *nightPref) set(args []string) error {
	switch {
	case len(args) == 1 && (args[0] == "on" || args[0] == "off"):
		n.Mode = args[0]
		return nil
	case args[0] == "auto" && (len(args) == 1 || len(args) == 3):
		if len(args) == 3 {
			for _, a := range args[1:] {
				if _, err := clockMinutes(a); err != nil {
					return err
				}
			}
			if args[1] == args[2] {
				return errors.New("night: FROM and TO are the same")
			}
			n.From, n.To = args[1], args[2]
		}
		n.Mode = "auto"
		return nil
	case len(args) == 1:
		w, err := strconv.Atoi(args[0])
		if err == nil && w >= 1 && w <= 100 {
			n.Warmth = w
			if n.Mode == "off" {
				n.Mode = "on"
			}
			return nil
		}
	}
	return errors.New("usage: night [on | off | auto [FROM TO] | WARMTH (1-100)]")
}

func zoomCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	var change func(*zoomPref) error
	if len(args) > 0 {
		change = func(z *zoomPref) error { return z.set(args[0]) }
	}
	z, err := changePref(ctx, env, "zoom", defZoom, change)
	if err == nil {
		fmt.Fprintf(env.out(), "zoom %d%%\n", z.Percent)
	}
	return err
}

func (z *zoomPref) set(how string) error {
	switch how {
	case "in":
		z.Percent = min(800, z.Percent*5/4)
	case "out":
		z.Percent = z.Percent * 4 / 5
		if z.Percent < 110 {
			z.Percent = 100
		}
	case "off":
		z.Percent = 100
	default:
		n, err := strconv.Atoi(strings.TrimSuffix(how, "%"))
		if err != nil || n < 100 || n > 800 {
			return errors.New("usage: zoom [PERCENT (100-800) | in | out | off]")
		}
		z.Percent = n
	}
	return nil
}

func displaysCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	var change func(*displaysPref) error
	if len(args) > 0 {
		change = func(d *displaysPref) error {
			if err := d.set(args); err != nil {
				return err
			}
			return d.check()
		}
	}
	d, err := changePref(ctx, env, "displays", defDisplays, change)
	if err != nil {
		return err
	}
	if g, name, err := findDisplay(env); err == nil {
		fmt.Fprintf(env.out(), "%s: %dx%d\n", name, g.Size().X, g.Size().Y)
	}
	if m, name := findMonitor(env); m != nil {
		if g := m.Monitor(); g != nil {
			shows := map[string]string{"extended": ", extends the desktop", "mirrored": ", shows the same picture"}[showingOn(m)]
			fmt.Fprintf(env.out(), "%s: %dx%d%s\n", name, g.Size().X, g.Size().Y, shows)
			if s, ok := m.(gpu.ModeSetter); ok {
				for _, md := range s.Modes() {
					fmt.Fprintf(env.out(), "  %s\n", modeName(md))
				}
			}
		} else {
			fmt.Fprintf(env.out(), "%s: no monitor\n", name)
		}
	}
	res := "its best resolution"
	if d.Pick != (gpu.Mode{}) {
		res = modeName(d.Pick)
	}
	fmt.Fprintf(env.out(), "a second monitor: %s, %s, turned %d degrees, %s\n", d.Mode, d.Side, d.Rotate, res)
	scale := "auto"
	if d.Scale > 0 {
		scale = strconv.Itoa(d.Scale)
	}
	fmt.Fprintf(env.out(), "scale %s, text %d%%\n", scale, d.Text)
	return nil
}

func modeName(m gpu.Mode) string { return fmt.Sprintf("%dx%d@%.0f", m.Width, m.Height, m.Hz) }

// set takes the words of the displays command.
func (d *displaysPref) set(args []string) error {
	bad := errors.New("usage: displays [extend | mirror | side right|left|above|below | rotate DEGREES | mode WxH[@HZ]|best | scale N|auto | text PERCENT]")
	if len(args) == 1 {
		d.Mode = args[0]
		if d.Mode != "extend" && d.Mode != "mirror" {
			return bad
		}
		return nil
	}
	if len(args) != 2 {
		return bad
	}
	n, numErr := strconv.Atoi(strings.TrimSuffix(args[1], "%"))
	switch args[0] {
	case "side":
		d.Side = args[1]
		return nil
	case "mode":
		d.Pick = gpu.Mode{}
		if args[1] == "best" {
			return nil
		}
		size, hz, _ := strings.Cut(args[1], "@")
		if _, err := fmt.Sscanf(size, "%dx%d", &d.Pick.Width, &d.Pick.Height); err != nil {
			return bad
		}
		d.Pick.Hz = 60
		if hz != "" {
			v, err := strconv.ParseFloat(hz, 64)
			if err != nil {
				return bad
			}
			d.Pick.Hz = v
		}
		return nil
	case "scale":
		if args[1] == "auto" {
			d.Scale = 0
			return nil
		}
		d.Scale = n
	case "rotate":
		d.Rotate = n
	case "text":
		d.Text = n
	default:
		return bad
	}
	return numErr
}
