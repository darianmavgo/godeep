package sh

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
)

const (
	clipHistTitle = "Clipboard History"
	clipHistKey   = "clip_history"
	clipHistMax   = 50
	clipEntryMax  = 4096
)

type clipEntry struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

func init() {
	builtins["cliphist"] = builtin{
		"cliphist [-text | ls | clear | copy N]: searchable Clipboard History stored in godeep.db (Shift+Cmd+V)",
		clipHistCmd,
	}
}

// pushClipHistory inserts text at the front of hist, deduplicating existing
// entries and capping length to maxItems.
func pushClipHistory(hist []clipEntry, text string, now time.Time, maxItems int) []clipEntry {
	if text == "" {
		return hist
	}
	if len(text) > clipEntryMax {
		text = text[:clipEntryMax]
	}
	if maxItems <= 0 {
		maxItems = clipHistMax
	}
	out := make([]clipEntry, 0, min(maxItems, len(hist)+1))
	out = append(out, clipEntry{Text: text, At: now})
	for _, e := range hist {
		if e.Text == text {
			continue
		}
		if len(out) >= maxItems {
			break
		}
		out = append(out, e)
	}
	return out
}

func filterClipHistory(hist []clipEntry, q string) []clipEntry {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return hist
	}
	var out []clipEntry
	for _, e := range hist {
		if strings.Contains(strings.ToLower(e.Text), q) {
			out = append(out, e)
		}
	}
	return out
}

func recordClipHistory(ctx context.Context, env Env, data []byte) {
	if len(data) == 0 || bytes.IndexByte(data, 0) >= 0 {
		return
	}
	text := string(data)
	if strings.TrimSpace(text) == "" {
		return
	}
	_, _ = changePref(ctx, env, clipHistKey, []clipEntry(nil), func(h *[]clipEntry) error {
		*h = pushClipHistory(*h, text, deskNow(env), clipHistMax)
		return nil
	})
}

func singleLinePreview(s string, maxLen int) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " ↵ ")
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > maxLen {
		return string(r[:maxLen-1]) + "…"
	}
	return s
}

func clipHistCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "clear":
			_, err := changePref(ctx, env, clipHistKey, []clipEntry(nil), func(h *[]clipEntry) error {
				*h = nil
				return nil
			})
			return err
		case "copy":
			if len(args) != 2 {
				return fmt.Errorf("usage: cliphist copy N")
			}
			idx, err := strconv.Atoi(args[1])
			if err != nil || idx < 1 {
				return fmt.Errorf("cliphist: invalid index %q", args[1])
			}
			hist, err := changePref(ctx, env, clipHistKey, []clipEntry(nil), nil)
			if err != nil {
				return err
			}
			if idx > len(hist) {
				return fmt.Errorf("cliphist: no entry %d", idx)
			}
			return copyClipboard(ctx, env, "", []byte(hist[idx-1].Text))
		case "ls", "-text":
			return printClipHistText(ctx, env)
		default:
			return fmt.Errorf("usage: cliphist [-text | ls | clear | copy N]")
		}
	}
	if env.OpenGio != nil {
		return env.OpenGio(ctx, clipHistTitle, newClipHistApp(env))
	}
	return printClipHistText(ctx, env)
}

func printClipHistText(ctx context.Context, env Env) error {
	hist, err := changePref(ctx, env, clipHistKey, []clipEntry(nil), nil)
	if err != nil {
		return err
	}
	if len(hist) == 0 {
		fmt.Fprintln(env.out(), "clipboard history is empty")
		return nil
	}
	now := deskNow(env)
	for i, e := range hist {
		fmt.Fprintf(env.out(), "%2d  %-10s  %s\n", i+1, ago(now, e.At), singleLinePreview(e.Text, 72))
	}
	return nil
}

func (dk *desktop) openClipHist(_ context.Context) {
	_ = dk.openGioIn(clipHistTitle, func(ctx context.Context, scale int) (*wm.Window, error) {
		sz := dk.m.Size()
		w := min(480*scale, max(320, sz.X-40))
		h := min(420*scale, max(280, sz.Y-60))
		return dk.m.NewWindow(ctx, clipHistTitle, w, h)
	}, newClipHistApp(dk.env))
}

type clipHistApp struct {
	env   Env
	th    *material.Theme
	close func()
	ctx   context.Context
	wake  chan struct{}

	mu      sync.Mutex
	hist    []clipEntry
	field   widget.Editor
	list    widget.List
	clicks  []widget.Clickable
	clearB  widget.Clickable
	closeB  widget.Clickable
	sel     int
	started bool
}

func newClipHistApp(env Env) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		a := &clipHistApp{env: env, th: th, close: close, ctx: context.Background(), wake: make(chan struct{}, 1)}
		a.field.SingleLine = true
		a.list.Axis = layout.Vertical
		return a
	}
}

func (a *clipHistApp) Closed()               {}
func (a *clipHistApp) Wake() <-chan struct{} { return a.wake }
func (a *clipHistApp) Window(ctx context.Context, _ *proc.Proc, _ *wm.Window) {
	a.ctx = ctx
	a.load(ctx)
}

func (a *clipHistApp) load(ctx context.Context) {
	h, _ := changePref(ctx, a.env, clipHistKey, []clipEntry(nil), nil)
	a.mu.Lock()
	a.hist = h
	a.mu.Unlock()
}

func (a *clipHistApp) Frame(gtx layout.Context) {
	th := a.th
	l := panel.Look(th)
	paint.Fill(gtx.Ops, l.Page)

	a.mu.Lock()
	all := append([]clipEntry(nil), a.hist...)
	a.mu.Unlock()
	shown := filterClipHistory(all, a.field.Text())
	if a.sel >= len(shown) {
		a.sel = max(0, len(shown)-1)
	}
	if len(a.clicks) < len(shown) {
		a.clicks = append(a.clicks, make([]widget.Clickable, len(shown)-len(a.clicks))...)
	}

	if !a.started {
		a.started = true
		gtx.Execute(key.FocusCmd{Tag: &a.field})
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &a.field, Name: key.NameEscape},
			key.Filter{Focus: &a.field, Name: key.NameReturn},
			key.Filter{Focus: &a.field, Name: key.NameEnter},
			key.Filter{Focus: &a.field, Name: key.NameUpArrow},
			key.Filter{Focus: &a.field, Name: key.NameDownArrow},
		)
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			switch ke.Name {
			case key.NameEscape:
				a.close()
				return
			case key.NameUpArrow:
				a.sel = max(0, a.sel-1)
			case key.NameDownArrow:
				a.sel = min(len(shown)-1, a.sel+1)
			case key.NameReturn, key.NameEnter:
				if a.sel >= 0 && a.sel < len(shown) {
					_ = copyClipboard(a.ctx, a.env, "", []byte(shown[a.sel].Text))
					a.close()
					return
				}
			}
		}
	}
	for i := range shown {
		if a.clicks[i].Clicked(gtx) {
			_ = copyClipboard(a.ctx, a.env, "", []byte(shown[i].Text))
			a.close()
			return
		}
	}
	if a.clearB.Clicked(gtx) {
		_, _ = changePref(a.ctx, a.env, clipHistKey, []clipEntry(nil), func(h *[]clipEntry) error {
			*h = nil
			return nil
		})
		a.load(a.ctx)
	}
	if a.closeB.Clicked(gtx) {
		a.close()
		return
	}

	now := deskNow(a.env)
	layout.UniformInset(14).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, panel.Title(th, clipHistTitle)),
					layout.Rigid(panel.Button(th, &a.clearB, "Clear")),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(panel.Button(th, &a.closeB, "×")),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return panel.Field(gtx, th, &a.field, "Filter clipboard history…")
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return panel.Frame(gtx, th, l.Edge, 4, func(gtx layout.Context) layout.Dimensions {
					if len(shown) == 0 {
						return layout.Center.Layout(gtx, panel.Line(th, 13, "No clipboard items.", l.Muted))
					}
					return material.List(th, &a.list).Layout(gtx, len(shown), func(gtx layout.Context, i int) layout.Dimensions {
						e := shown[i]
						return panel.Row(gtx, th, &a.clicks[i], i == a.sel, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, panel.Line(th, 13, singleLinePreview(e.Text, 56), l.Text)),
								layout.Rigid(layout.Spacer{Width: 8}.Layout),
								layout.Rigid(panel.Line(th, 11, ago(now, e.At), l.Muted)),
							)
						})
					})
				})
			}),
		)
	})
}
