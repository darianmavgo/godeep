package gomiumgio

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	house "godeep/kernel/style"
	"godeep/pkg/web/content"
)

const devToolsH = unit.Dp(220)

type devToolsTab int

const (
	devTabConsole devToolsTab = iota
	devTabNetwork
)

type devToolsState struct {
	open       bool
	tab        devToolsTab
	consoleBtn widget.Clickable
	networkBtn widget.Clickable
	clearBtn   widget.Clickable
	closeBtn   widget.Clickable
	list       widget.List
	input      widget.Editor
	history    []string
	histIdx    int
}

func (d *devToolsState) init() {
	d.list.Axis = layout.Vertical
	d.input.SingleLine = true
	d.input.Submit = true
	d.histIdx = -1
}

// ToggleDevTools opens or closes the bottom DevTools drawer, focusing the JS
// console prompt when opened on the Console tab.
func (w *Tab) ToggleDevTools(gtx layout.Context) {
	w.devtools.open = !w.devtools.open
	if w.devtools.open && w.devtools.tab == devTabConsole && w.web.has() {
		gtx.Execute(key.FocusCmd{Tag: &w.devtools.input})
	}
}

// EvalDevTools evaluates a JS expression against the active page's QuickJS
// runtime, records it in console command history, and marks the viewport dirty
// if the DOM changed.
func (w *Tab) EvalDevTools(expr string) (string, error) {
	expr = strings.TrimSpace(expr)
	w.takeBack(-1)
	if expr == "" || w.web.page == nil {
		return "", nil
	}
	if len(w.devtools.history) == 0 || w.devtools.history[len(w.devtools.history)-1] != expr {
		w.devtools.history = append(w.devtools.history, expr)
	}
	w.devtools.histIdx = len(w.devtools.history)
	val, err := w.web.page.EvalConsole(expr)
	if w.web.page.ConsumeDOMChanged() {
		w.web.dirtyLayout = true
		w.web.dirtyPaint = true
	}
	w.drainPageSignals()
	return val, err
}

func (w *Tab) devToolsDrawer(gtx layout.Context) layout.Dimensions {
	if !w.devtools.open {
		return layout.Dimensions{}
	}
	w.handleDevToolsEvents(gtx)
	h := min(gtx.Dp(devToolsH), max(gtx.Dp(120), gtx.Constraints.Max.Y/2))
	width := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(width, h))
	defer clip.Rect{Max: image.Pt(width, h)}.Push(gtx.Ops).Pop()

	fill(gtx, w.pal.head, image.Pt(width, h))
	hline(gtx, w.pal.ruleStrong, 0, width)

	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(w.devToolsHeader),
		layout.Flexed(1, w.devToolsBody),
		layout.Rigid(w.devToolsPrompt),
	)
	return layout.Dimensions{Size: image.Pt(width, h)}
}

func (w *Tab) handleDevToolsEvents(gtx layout.Context) {
	if w.devtools.consoleBtn.Clicked(gtx) {
		w.devtools.tab = devTabConsole
	}
	if w.devtools.networkBtn.Clicked(gtx) {
		w.devtools.tab = devTabNetwork
	}
	if w.devtools.clearBtn.Clicked(gtx) && w.web.has() {
		if w.devtools.tab == devTabConsole {
			w.web.shown().ClearConsole()
		} else {
			w.web.shown().ClearNetwork()
		}
	}
	if w.devtools.closeBtn.Clicked(gtx) {
		w.devtools.open = false
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &w.devtools.input, Name: key.NameUpArrow},
			key.Filter{Focus: &w.devtools.input, Name: key.NameDownArrow},
			key.Filter{Focus: &w.devtools.input, Name: key.NameEscape},
		)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameEscape:
			w.devtools.open = false
			gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
			return
		case key.NameUpArrow:
			if len(w.devtools.history) > 0 {
				if w.devtools.histIdx <= 0 || w.devtools.histIdx > len(w.devtools.history) {
					w.devtools.histIdx = len(w.devtools.history) - 1
				} else {
					w.devtools.histIdx--
				}
				w.devtools.input.SetText(w.devtools.history[w.devtools.histIdx])
				w.devtools.input.SetCaret(w.devtools.input.Len(), w.devtools.input.Len())
			}
		case key.NameDownArrow:
			if len(w.devtools.history) > 0 && w.devtools.histIdx >= 0 {
				w.devtools.histIdx++
				if w.devtools.histIdx >= len(w.devtools.history) {
					w.devtools.histIdx = len(w.devtools.history)
					w.devtools.input.SetText("")
				} else {
					w.devtools.input.SetText(w.devtools.history[w.devtools.histIdx])
					w.devtools.input.SetCaret(w.devtools.input.Len(), w.devtools.input.Len())
				}
			}
		}
	}
	for {
		ev, ok := w.devtools.input.Update(gtx)
		if !ok {
			break
		}
		if s, ok := ev.(widget.SubmitEvent); ok {
			expr := strings.TrimSpace(s.Text)
			w.devtools.input.SetText("")
			if expr != "" {
				_, _ = w.EvalDevTools(expr)
			}
		}
	}
}

func (w *Tab) devToolsHeader(gtx layout.Context) layout.Dimensions {
	h := gtx.Dp(28)
	width := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(width, h))
	fill(gtx, w.pal.strip, image.Pt(width, h))
	hline(gtx, w.pal.rule, h-1, width)

	var consoleCount, consoleErrs, netCount int
	if p := w.web.shown(); p != nil {
		cs := p.ConsoleSnapshot()
		ns := p.NetworkSnapshot()
		consoleCount = len(cs)
		netCount = len(ns)
		for _, c := range cs {
			if c.Level == "error" {
				consoleErrs++
			}
		}
	}
	consoleLabel := fmt.Sprintf("Console (%d)", consoleCount)
	if consoleErrs > 0 {
		consoleLabel = fmt.Sprintf("Console (%d · %d err)", consoleCount, consoleErrs)
	}
	netLabel := fmt.Sprintf("Network (%d)", netCount)

	return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(w.devTabButton(&w.devtools.consoleBtn, consoleLabel, w.devtools.tab == devTabConsole)),
			layout.Rigid(gap(4)),
			layout.Rigid(w.devTabButton(&w.devtools.networkBtn, netLabel, w.devtools.tab == devTabNetwork)),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, h)}
			}),
			layout.Rigid(w.devSmallButton(&w.devtools.clearBtn, "Clear")),
			layout.Rigid(gap(4)),
			layout.Rigid(w.devSmallButton(&w.devtools.closeBtn, "×")),
		)
	})
}

func (w *Tab) devTabButton(c *widget.Clickable, label string, active bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			m := op.Record(gtx.Ops)
			d := layout.Inset{Left: 8, Right: 8, Top: 3, Bottom: 3}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				col := w.pal.dim
				wt := font.Normal
				if active {
					col = w.pal.ink
					wt = font.Bold
				}
				return w.text(gtx, label, mono, 11.5, col, wt)
			})
			call := m.Stop()
			if active {
				w.rounded(gtx, d.Size, w.pal.chosen)
			} else if c.Hovered() {
				w.rounded(gtx, d.Size, withAlpha(w.pal.ink, 0x14))
			}
			call.Add(gtx.Ops)
			return d
		})
	}
}

func (w *Tab) devSmallButton(c *widget.Clickable, label string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			m := op.Record(gtx.Ops)
			d := layout.Inset{Left: 6, Right: 6, Top: 2, Bottom: 2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return w.text(gtx, label, mono, 11, w.pal.dim, font.Normal)
			})
			call := m.Stop()
			if c.Hovered() {
				w.rounded(gtx, d.Size, withAlpha(w.pal.ink, 0x18))
			}
			call.Add(gtx.Ops)
			return d
		})
	}
}

func (w *Tab) devToolsBody(gtx layout.Context) layout.Dimensions {
	if !w.web.has() {
		return layout.Inset{Left: 12, Top: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return w.text(gtx, "No active web page.", mono, 12, w.pal.dim, font.Normal)
		})
	}
	if w.devtools.tab == devTabNetwork {
		return w.devNetworkList(gtx, w.web.shown().NetworkSnapshot())
	}
	return w.devConsoleList(gtx, w.web.shown().ConsoleSnapshot())
}

func (w *Tab) devConsoleList(gtx layout.Context, entries []content.ConsoleEntry) layout.Dimensions {
	if len(entries) == 0 {
		return layout.Inset{Left: 12, Top: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return w.text(gtx, "Console is empty. Type a JS expression below.", mono, 11.5, w.pal.dim, font.Normal)
		})
	}
	return layout.Inset{Left: 8, Right: 8, Top: 4, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(w.th, &w.devtools.list).Layout(gtx, len(entries), func(gtx layout.Context, i int) layout.Dimensions {
			e := entries[i]
			col := w.pal.ink
			prefix := "›"
			switch e.Level {
			case "error":
				col = house.Bad
				prefix = "✖"
			case "warn":
				col = rgb(0xe5a93c)
				prefix = "▲"
			case "eval":
				col = w.pal.accent
				prefix = ">"
			case "result":
				col = w.pal.dim
				prefix = "←"
			}
			line := fmt.Sprintf("%s [%s] %s", prefix, e.Level, e.Text)
			return layout.Inset{Top: 2, Bottom: 2, Left: 4, Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return w.text(gtx, line, mono, 11.5, col, font.Normal)
			})
		})
	})
}

func (w *Tab) devNetworkList(gtx layout.Context, entries []content.NetworkEntry) layout.Dimensions {
	if len(entries) == 0 {
		return layout.Inset{Left: 12, Top: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return w.text(gtx, "No network requests recorded.", mono, 11.5, w.pal.dim, font.Normal)
		})
	}
	return layout.Inset{Left: 8, Right: 8, Top: 4, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(w.th, &w.devtools.list).Layout(gtx, len(entries), func(gtx layout.Context, i int) layout.Dimensions {
			e := entries[i]
			col := w.pal.ink
			if e.Error != "" || e.Status >= 400 {
				col = house.Bad
			} else if e.Status >= 200 && e.Status < 300 {
				col = rgb(0x52c48c)
			}
			status := fmt.Sprintf("%d", e.Status)
			if e.Error != "" && e.Status == 0 {
				status = "ERR"
			}
			line := fmt.Sprintf("%-4s %-3s %-10s %4dms %7s  %s", e.Method, status, e.Kind, e.DurationMS, bytesize(e.Bytes), e.URL)
			if e.Error != "" {
				line += " (" + e.Error + ")"
			}
			answer := "" // the server's own words
			if e.Error != "" || e.Status >= 400 {
				answer = strings.Join(strings.Fields(e.ResBody), " ")
			}
			return layout.Inset{Top: 2, Bottom: 2, Left: 4, Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if answer == "" {
					return w.text(gtx, line, mono, 11.5, col, font.Normal)
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return w.text(gtx, line, mono, 11.5, col, font.Normal)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := material.Label(w.th, 11.5, answer)
						l.Font, l.Color, l.MaxLines = mono, w.pal.dim, 4
						return layout.Inset{Left: 36}.Layout(gtx, l.Layout)
					}),
				)
			})
		})
	})
}

func (w *Tab) devToolsPrompt(gtx layout.Context) layout.Dimensions {
	if w.devtools.tab != devTabConsole || !w.web.has() {
		return layout.Dimensions{}
	}
	h := gtx.Dp(26)
	width := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(width, h))
	fill(gtx, w.pal.page, image.Pt(width, h))
	hline(gtx, w.pal.rule, 0, width)
	return layout.Inset{Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return w.text(gtx, "> ", mono, 12, w.pal.accent, font.Bold)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = 0
				e := material.Editor(w.th, &w.devtools.input, "Evaluate JavaScript in page context...")
				e.Font, e.TextSize = mono, 12
				e.Color, e.HintColor, e.SelectionColor = w.pal.ink, w.pal.dim, withAlpha(w.pal.accent, 0x60)
				return e.Layout(gtx)
			}),
		)
	})
}

// devStatusColor is a tiny helper kept for clarity.
var _ = color.NRGBA{}
