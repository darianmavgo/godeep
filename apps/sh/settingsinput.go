package sh

import (
	"context"
	"fmt"
	"slices"

	"gioui.org/layout"

	"godeep/kernel/input"
)

// The Settings window's Keyboard, Trackpad & Mouse and Date & Time panes.

// pref changes one choice of desktop.prefs in the background.
func setPref[T any](a *settingsApp, key string, def T, change func(*T)) {
	a.work(func(ctx context.Context) error {
		_, err := changePref(ctx, a.env, key, def, func(v *T) error {
			change(v)
			if c, ok := any(*v).(interface{ check() error }); ok {
				return c.check()
			}
			return nil
		})
		return err
	}, nil)
}

func ms(n int) string { return fmt.Sprintf("%d ms", n) }

func percent(n int) string { return fmt.Sprintf("%d%%", n) }

func (a *settingsApp) keyboardRows() []layout.Widget {
	k := &a.s.keys
	set := func(f func(*keyboardPref)) {
		n := *k
		n.Layouts = slices.Clone(k.Layouts)
		f(&n)
		*k = n
		setPref(a, "keyboard", defKeyboard, func(v *keyboardPref) { *v = n })
	}
	repeat := "Until a held key repeats"
	delay := k.Delay
	if delay == 0 {
		delay = defKeyboard.Delay
	}
	rows := []layout.Widget{
		a.row("Key repeat", "", a.toggle("kbd-repeat", k.Delay != 0, func(on bool) {
			set(func(k *keyboardPref) {
				k.Delay = 0
				if on {
					k.Delay = defKeyboard.Delay
				}
			})
		})),
	}
	if k.Delay != 0 {
		rows = append(rows,
			a.row("Delay", repeat, a.slider("kbd-delay", 150, 1000, delay, ms, func(n int) { set(func(k *keyboardPref) { k.Delay = n }) })),
			a.row("Speed", "Between repeats", a.slider("kbd-rate", 10, 120, k.Rate, ms, func(n int) { set(func(k *keyboardPref) { k.Rate = n }) })))
	}
	names := []string{"Caps Lock", "Control", "Escape", "Command", "Nothing"}
	rows = append(rows,
		a.row("Caps Lock key", "", a.choose("kbd-caps", names, slices.Index(input.CapsKeys, k.Caps), func(i int) {
			set(func(k *keyboardPref) { k.Caps = input.CapsKeys[i] })
		})),
		a.head("Layouts"))
	for i, l := range k.Layouts {
		what := ""
		var ws []layout.Widget
		if i == 0 {
			what = "in use"
		} else {
			ws = append(ws, a.button("kbd-use\x00"+l, "Use", func() {
				set(func(k *keyboardPref) {
					k.Layouts = append([]string{l}, slices.DeleteFunc(k.Layouts, func(s string) bool { return s == l })...)
				})
			}))
		}
		if len(k.Layouts) > 1 {
			ws = append(ws, a.button("kbd-del\x00"+l, "Remove", func() {
				set(func(k *keyboardPref) {
					k.Layouts = slices.DeleteFunc(k.Layouts, func(s string) bool { return s == l })
				})
			}))
		}
		rows = append(rows, a.row(layoutLabel(l), what, several(ws...)))
	}
	rows = append(rows, a.text("With several, Ctrl+Space goes to the next."), a.head("Add a layout"))
	for _, l := range input.LayoutNames() {
		if !slices.Contains(k.Layouts, l) {
			rows = append(rows, a.row(layoutLabel(l), "", a.button("kbd-add\x00"+l, "Add", func() {
				set(func(k *keyboardPref) { k.Layouts = append(k.Layouts, l) })
			})))
		}
	}
	return append(rows, a.row("Try it", "", a.field("kbd-try", "Type here", "", 300, 0, nil)))
}

func layoutLabel(name string) string {
	if l := input.Layouts[name]; l != nil {
		return l.Label
	}
	return name
}

func (a *settingsApp) pointerRows() []layout.Widget {
	p := &a.s.ptr
	set := func(f func(*pointerPref)) {
		f(p)
		n := *p
		setPref(a, "pointer", defPointer, func(v *pointerPref) { *v = n })
	}
	dir, what := 0, "Wheel or fingers away from you: the page goes up."
	if p.Natural {
		dir, what = 1, "The page follows your fingers, as on a Mac."
	}
	return []layout.Widget{
		a.row("Pointer speed", "", a.slider("ptr-speed", 25, 300, p.Speed, percent, func(n int) { set(func(p *pointerPref) { p.Speed = n }) })),
		a.row("Scroll speed", "", a.slider("ptr-scroll", 25, 300, p.Scroll, percent, func(n int) { set(func(p *pointerPref) { p.Scroll = n }) })),
		a.row("Scroll direction", what, a.choose("ptr-direction", []string{"Standard", "Natural"}, dir, func(i int) { set(func(p *pointerPref) { p.Natural = i == 1 }) })),
		a.row("Tap to click", "One finger: click. Two fingers: right click.", a.toggle("ptr-tap", p.Tap, func(on bool) { set(func(p *pointerPref) { p.Tap = on }) })),
	}
}

func (a *settingsApp) clockRows() []layout.Widget {
	c := &a.s.clock
	set := func(key, value string) {
		a.work(func(ctx context.Context) error { return setClock(ctx, a.env, key, value) }, nil)
	}
	zone := c.Zone
	if zone == "" {
		zone = "This computer's"
	}
	week := 0
	if c.Sunday {
		week = 1
	}
	format := -1
	var names []string
	for i, f := range clockFormats {
		names = append(names, f.name)
		if c.Format == f.layout {
			format = i
		}
	}
	rows := []layout.Widget{
		a.row(a.s.now.Format("Monday 2 January 2006, 15:04"), zone+a.s.now.Format(" (MST, -07:00)"), nil),
		a.head("Clock in the bar"),
		a.row("Short", "", a.choose("clock-format", names[:3], format, func(i int) {
			c.Format = clockFormats[i].layout
			set("date_format", c.Format)
		})),
		a.row("Long", "", several(a.choose("clock-format2", names[3:], format-3, func(i int) {
			c.Format = clockFormats[i+3].layout
			set("date_format", c.Format)
		}), a.button("clock-default", "Default", func() {
			c.Format = ""
			set("date_format", "")
		}))),
		a.row("Weeks start on", "", a.choose("clock-week", []string{"Monday", "Sunday"}, week, func(i int) {
			c.Sunday = i == 1
			set("week_start", []string{"monday", "sunday"}[i])
		})),
		a.head("Time zone"),
		a.row("Find", "A city, or a name like Europe/Berlin and Return", a.field("clock-zone", "City", "", 220, 0, func(s string) {
			if l := findZones(s); len(l) == 1 {
				s = l[0]
			}
			set("zone", s)
		})),
	}
	if text := a.typed("clock-zone"); text != "" {
		list := findZones(text)
		for _, z := range list[:min(len(list), 12)] {
			rows = append(rows, a.row(z, zoneTime(a.env, z), a.button("clock-set\x00"+z, "Use", func() {
				delete(a.edits, "clock-zone")
				set("zone", z)
			})))
		}
	}
	return rows
}
