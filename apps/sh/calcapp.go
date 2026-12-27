package sh

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
)

const calcTitle = "Calculator"

func init() {
	builtins["calc"] = builtin{
		"calc [EXPR | -text]: macOS-style Calculator (Basic & Programmer DEC/HEX/BIN) using Spotlight's expression engine",
		calcCmd,
	}
}

func formatProgrammerBases(v int64) (dec, hex, bin string) {
	return strconv.FormatInt(v, 10), fmt.Sprintf("0x%X", uint64(v)), "0b" + strconv.FormatUint(uint64(v), 2)
}

func calcCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) > 0 && args[0] != "-text" {
		expr := strings.Join(args, " ")
		v, ok := calc(expr)
		if !ok {
			return fmt.Errorf("calc: invalid expression %q", expr)
		}
		fmt.Fprintln(env.out(), strconv.FormatFloat(v, 'g', 12, 64))
		return nil
	}
	if len(args) == 0 && env.OpenGio != nil {
		return env.OpenGio(ctx, calcTitle, newCalcApp(env))
	}
	fmt.Fprintln(env.out(), "usage: calc EXPR (or run `calc` on the desktop)")
	return nil
}

func (dk *desktop) openCalc(_ context.Context) {
	_ = dk.openGioIn(calcTitle, func(ctx context.Context, scale int) (*wm.Window, error) {
		sz := dk.m.Size()
		w := min(340*scale, max(260, sz.X-40))
		h := min(470*scale, max(360, sz.Y-60))
		return dk.m.NewWindow(ctx, calcTitle, w, h)
	}, newCalcApp(dk.env))
}

var calcKeys = [5][4]string{
	{"C", "(", ")", "÷"},
	{"7", "8", "9", "×"},
	{"4", "5", "6", "−"},
	{"1", "2", "3", "+"},
	{"0", ".", "⌫", "="},
}

type calcApp struct {
	env   Env
	th    *material.Theme
	close func()
	ctx   context.Context
	wake  chan struct{}

	expr    string
	result  string
	hasVal  bool
	val     float64
	prog    bool
	note    string
	modeB   widget.Clickable
	copyB   widget.Clickable
	keyBtns [5][4]widget.Clickable
}

func newCalcApp(env Env) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		return &calcApp{env: env, th: th, close: close, ctx: context.Background(), wake: make(chan struct{}, 1), result: "0"}
	}
}

func (a *calcApp) Closed()                                      {}
func (a *calcApp) Wake() <-chan struct{}                        { return a.wake }
func (a *calcApp) Window(ctx context.Context, _ *proc.Proc, _ *wm.Window) { a.ctx = ctx }

func (a *calcApp) press(k string) {
	a.note = ""
	switch k {
	case "C":
		a.expr, a.result, a.hasVal = "", "0", false
	case "⌫":
		r := []rune(a.expr)
		if len(r) > 0 {
			a.expr = string(r[:len(r)-1])
		}
	case "=":
		if v, ok := calc(a.expr); ok {
			a.val, a.hasVal = v, true
			a.result = strconv.FormatFloat(v, 'g', 12, 64)
		} else if v, err := strconv.ParseFloat(strings.TrimSpace(a.expr), 64); err == nil {
			a.val, a.hasVal = v, true
			a.result = strconv.FormatFloat(v, 'g', 12, 64)
		} else {
			a.result, a.hasVal = "Error", false
		}
	default:
		a.expr += k
		if v, ok := calc(a.expr); ok {
			a.val, a.hasVal = v, true
			a.result = strconv.FormatFloat(v, 'g', 12, 64)
		}
	}
}

func (a *calcApp) Frame(gtx layout.Context) {
	th := a.th
	l := panel.Look(th)
	paint.Fill(gtx.Ops, l.Page)

	if a.modeB.Clicked(gtx) {
		a.prog = !a.prog
	}
	if a.copyB.Clicked(gtx) && a.result != "" && a.result != "Error" {
		_ = copyClipboard(a.ctx, a.env, "", []byte(a.result))
		a.note = "Copied"
	}
	for r := range 5 {
		for c := range 4 {
			if a.keyBtns[r][c].Clicked(gtx) {
				a.press(calcKeys[r][c])
			}
		}
	}

	modeLabel := "Basic"
	if a.prog {
		modeLabel = "Programmer"
	}
	exprShown := a.expr
	if exprShown == "" {
		exprShown = " "
	}

	layout.UniformInset(14).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		ch := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, panel.Title(th, calcTitle)),
					layout.Rigid(panel.Button(th, &a.modeB, modeLabel)),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
					return a.copyB.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
							layout.Rigid(panel.Line(th, 13, exprShown, l.Muted)),
							layout.Rigid(layout.Spacer{Height: 4}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(th, 30, a.result)
								lbl.Font.Weight = font.Bold
								lbl.MaxLines = 1
								return lbl.Layout(gtx)
							}),
						)
					})
				})
			}),
		}
		if a.prog && a.hasVal && math.Abs(a.val) < 1e15 {
			dec, hex, bin := formatProgrammerBases(int64(math.Round(a.val)))
			ch = append(ch, layout.Rigid(layout.Spacer{Height: 6}.Layout))
			ch = append(ch, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(panel.Line(th, 11, "DEC  "+dec, l.Text)),
						layout.Rigid(panel.Line(th, 11, "HEX  "+hex, l.Text)),
						layout.Rigid(panel.Line(th, 11, "BIN  "+bin, l.Muted)),
					)
				})
			}))
		}
		if a.note != "" {
			ch = append(ch, layout.Rigid(layout.Spacer{Height: 4}.Layout))
			ch = append(ch, layout.Rigid(panel.Line(th, 11, a.note, l.Accent)))
		}
		ch = append(ch, layout.Rigid(layout.Spacer{Height: 10}.Layout))
		for r := range 5 {
			rr := r
			ch = append(ch, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				rowCh := make([]layout.FlexChild, 0, 7)
				for c := range 4 {
					cc := c
					k := calcKeys[rr][cc]
					if c > 0 {
						rowCh = append(rowCh, layout.Rigid(layout.Spacer{Width: 6}.Layout))
					}
					rowCh = append(rowCh, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						if k == "=" || cc == 3 {
							return panel.Primary(th, &a.keyBtns[rr][cc], k)(gtx)
						}
						return panel.Button(th, &a.keyBtns[rr][cc], k)(gtx)
					}))
				}
				return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, rowCh...)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ch...)
	})
}
