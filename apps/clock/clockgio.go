package clock

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/style"
	"godeep/pkg/panel"
)

// Tab identifies the active view in the Gio clock application.
type Tab int

const (
	TabClock Tab = iota
	TabTimerStopwatch
	TabCalendar
)

// GioOptions connects the clock GioApp to the host window lifecycle.
type GioOptions struct {
	Close  func()
	Events *EventStore
	Now    func() time.Time
}

// GioApp is a dark-themed Gio desktop window with Clock, Timer/Stopwatch,
// and Calendar tabs styled with pkg/panel and kernel/style.
type GioApp struct {
	th     *material.Theme
	opts   GioOptions
	events *EventStore
	nowFn  func() time.Time

	activeTab Tab
	tabBtns   [3]widget.Clickable

	// Timer & Stopwatch controls
	timer         *Timer
	stopwatch     Stopwatch
	timerDurEd    widget.Editor
	timerStartBtn widget.Clickable
	timerResetBtn widget.Clickable
	swStartBtn    widget.Clickable
	swLapBtn      widget.Clickable
	swResetBtn    widget.Clickable
	lapList       widget.List

	// Calendar controls
	calYear     int
	calMonth    time.Month
	prevMonBtn  widget.Clickable
	nextMonBtn  widget.Clickable
	dateEd      widget.Editor
	titleEd     widget.Editor
	timeEd      widget.Editor
	addEventBtn widget.Clickable
	eventList   widget.List
	eventBtns   []widget.Clickable
	errText     string
}

// NewGioApp creates a new dark-themed Gio clock/timer/calendar window.
func NewGioApp(th *material.Theme, opts GioOptions) *GioApp {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	es := opts.Events
	if es == nil {
		es = NewEventStore(nil)
	}
	now := nowFn()
	a := &GioApp{
		th:       th,
		opts:     opts,
		events:   es,
		nowFn:    nowFn,
		timer:    NewTimer(5 * time.Minute),
		calYear:  now.Year(),
		calMonth: now.Month(),
	}
	a.timerDurEd.SingleLine = true
	a.timerDurEd.SetText("5m")
	a.dateEd.SingleLine = true
	a.dateEd.SetText(now.Format("2006-01-02"))
	a.titleEd.SingleLine = true
	a.timeEd.SingleLine = true
	a.lapList.Axis = layout.Vertical
	a.eventList.Axis = layout.Vertical
	return a
}

// ActiveTab returns the currently selected tab.
func (a *GioApp) ActiveTab() Tab { return a.activeTab }

// SetActiveTab switches the active tab.
func (a *GioApp) SetActiveTab(t Tab) { a.activeTab = t }

// Layout renders one frame of the clock application.
func (a *GioApp) Layout(gtx layout.Context) layout.Dimensions {
	if a.handleKeys(gtx) {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}

	look := panel.Look(a.th)
	fillRect(gtx, gtx.Constraints.Max, look.Page)

	for i := range a.tabBtns {
		if a.tabBtns[i].Clicked(gtx) {
			a.activeTab = Tab(i)
		}
	}

	return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.layoutTabs(gtx, look)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				switch a.activeTab {
				case TabClock:
					return a.layoutClockTab(gtx, look)
				case TabTimerStopwatch:
					return a.layoutTimerStopwatchTab(gtx, look)
				case TabCalendar:
					return a.layoutCalendarTab(gtx, look)
				default:
					return layout.Dimensions{}
				}
			}),
		)
	})
}

func (a *GioApp) handleKeys(gtx layout.Context) bool {
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			if a.opts.Close != nil {
				a.opts.Close()
				return true
			}
		}
	}
	event.Op(gtx.Ops, a)
	return false
}

func (a *GioApp) layoutTabs(gtx layout.Context, look style.Look) layout.Dimensions {
	labels := [3]string{"Clock", "Timer / Stopwatch", "Calendar"}
	return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceEnd}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutTabBtn(gtx, 0, labels[0], look)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutTabBtn(gtx, 1, labels[1], look)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutTabBtn(gtx, 2, labels[2], look)
		}),
	)
}

func (a *GioApp) layoutTabBtn(gtx layout.Context, idx int, label string, look style.Look) layout.Dimensions {
	btn := material.Button(a.th, &a.tabBtns[idx], label)
	if a.activeTab == Tab(idx) {
		btn.Background = look.Accent
		btn.Color = look.Page
	} else {
		btn.Background = look.Card
		btn.Color = look.Text
	}
	btn.TextSize = unit.Sp(13)
	return btn.Layout(gtx)
}

func (a *GioApp) layoutClockTab(gtx layout.Context, look style.Look) layout.Dimensions {
	now := a.nowFn()
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(a.th, unit.Sp(44), now.Format("15:04:05"))
				lbl.Color = look.Text
				lbl.Font.Weight = font.Bold
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(panel.Line(a.th, 16, now.Format("Monday, 02 January 2006"), look.Muted)),
		)
	})
}

func (a *GioApp) layoutTimerStopwatchTab(gtx layout.Context, look style.Look) layout.Dimensions {
	now := a.nowFn()
	if a.timerStartBtn.Clicked(gtx) {
		if a.timer.Running() {
			a.timer.Pause(now)
		} else {
			if a.timer.Remaining(now) == 0 {
				if d, err := time.ParseDuration(a.timerDurEd.Text()); err == nil && d > 0 {
					a.timer.SetDuration(d)
				}
			}
			a.timer.Start(now)
		}
	}
	if a.timerResetBtn.Clicked(gtx) {
		if d, err := time.ParseDuration(a.timerDurEd.Text()); err == nil && d > 0 {
			a.timer.SetDuration(d)
		} else {
			a.timer.Reset()
		}
	}
	if a.swStartBtn.Clicked(gtx) {
		if a.stopwatch.Running() {
			a.stopwatch.Stop(now)
		} else {
			a.stopwatch.Start(now)
		}
	}
	if a.swLapBtn.Clicked(gtx) {
		a.stopwatch.Lap(now)
	}
	if a.swResetBtn.Clicked(gtx) {
		a.stopwatch.Reset()
	}

	timerLabel := "Start"
	if a.timer.Running() {
		timerLabel = "Pause"
	}
	swLabel := "Start"
	if a.stopwatch.Running() {
		swLabel = "Stop"
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(panel.Line(a.th, 14, "Countdown Timer", look.Accent)),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(a.th, unit.Sp(28), FormatDuration(a.timer.Remaining(now)))
			lbl.Color = look.Text
			lbl.Font.Weight = font.Bold
			return lbl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					ed := material.Editor(a.th, &a.timerDurEd, "5m")
					ed.Color = look.Text
					ed.HintColor = look.Muted
					gtx.Constraints.Max.X = gtx.Dp(unit.Dp(90))
					return ed.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(material.Button(a.th, &a.timerStartBtn, timerLabel).Layout),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(material.Button(a.th, &a.timerResetBtn, "Reset").Layout),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(18)}.Layout),
		layout.Rigid(panel.Line(a.th, 14, "Stopwatch", look.Accent)),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(a.th, unit.Sp(28), FormatDuration(a.stopwatch.Elapsed(now)))
			lbl.Color = look.Text
			lbl.Font.Weight = font.Bold
			return lbl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(material.Button(a.th, &a.swStartBtn, swLabel).Layout),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(material.Button(a.th, &a.swLapBtn, "Lap").Layout),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(material.Button(a.th, &a.swResetBtn, "Reset").Layout),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			laps := a.stopwatch.Laps()
			return a.lapList.Layout(gtx, len(laps), func(gtx layout.Context, i int) layout.Dimensions {
				return panel.Line(a.th, 12, fmt.Sprintf("Lap %d: %s", i+1, FormatDuration(laps[i])), look.Muted)(gtx)
			})
		}),
	)
}

func (a *GioApp) layoutCalendarTab(gtx layout.Context, look style.Look) layout.Dimensions {
	if a.prevMonBtn.Clicked(gtx) {
		t := time.Date(a.calYear, a.calMonth-1, 1, 0, 0, 0, 0, time.UTC)
		a.calYear, a.calMonth = t.Year(), t.Month()
	}
	if a.nextMonBtn.Clicked(gtx) {
		t := time.Date(a.calYear, a.calMonth+1, 1, 0, 0, 0, 0, time.UTC)
		a.calYear, a.calMonth = t.Year(), t.Month()
	}
	if a.addEventBtn.Clicked(gtx) {
		if _, err := a.events.Add(context.Background(), a.dateEd.Text(), a.titleEd.Text(), a.timeEd.Text()); err != nil {
			a.errText = err.Error()
		} else {
			a.errText = ""
			a.titleEd.SetText("")
			a.timeEd.SetText("")
		}
	}

	events := a.events.List()
	if len(a.eventBtns) < len(events) {
		a.eventBtns = make([]widget.Clickable, len(events))
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(material.Button(a.th, &a.prevMonBtn, "<").Layout),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(panel.Line(a.th, 15, fmt.Sprintf("%s %d", a.calMonth.String(), a.calYear), look.Text)),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(material.Button(a.th, &a.nextMonBtn, ">").Layout),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(panel.Line(a.th, 12, FormatCalendar(a.calYear, a.calMonth, a.nowFn()), look.Text)),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Rigid(panel.Line(a.th, 13, "Add Event", look.Accent)),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					ed := material.Editor(a.th, &a.dateEd, "YYYY-MM-DD")
					ed.Color = look.Text
					ed.HintColor = look.Muted
					gtx.Constraints.Max.X = gtx.Dp(unit.Dp(100))
					return ed.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					ed := material.Editor(a.th, &a.titleEd, "Event title")
					ed.Color = look.Text
					ed.HintColor = look.Muted
					return ed.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					ed := material.Editor(a.th, &a.timeEd, "HH:MM")
					ed.Color = look.Text
					ed.HintColor = look.Muted
					gtx.Constraints.Max.X = gtx.Dp(unit.Dp(60))
					return ed.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(material.Button(a.th, &a.addEventBtn, "Add").Layout),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if a.errText == "" {
				return layout.Dimensions{}
			}
			return panel.Line(a.th, 12, a.errText, color.NRGBA{R: 0xf7, G: 0x76, B: 0x8e, A: 0xff})(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(events) == 0 {
				return panel.Line(a.th, 12, "No scheduled events.", look.Muted)(gtx)
			}
			return a.eventList.Layout(gtx, len(events), func(gtx layout.Context, i int) layout.Dimensions {
				ev := events[i]
				label := fmt.Sprintf("#%d  %s  %s", ev.ID, ev.Date, ev.Title)
				if ev.Time != "" {
					label = fmt.Sprintf("#%d  %s %s  %s", ev.ID, ev.Date, ev.Time, ev.Title)
				}
				return panel.Row(gtx, a.th, &a.eventBtns[i], false, func(gtx layout.Context) layout.Dimensions {
					return panel.Line(a.th, 12, label, look.Text)(gtx)
				})
			})
		}),
	)
}

func fillRect(gtx layout.Context, sz image.Point, col color.NRGBA) {
	if sz.X <= 0 || sz.Y <= 0 {
		return
	}
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	paint.ColorOp{Color: col}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}
