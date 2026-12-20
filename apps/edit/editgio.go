package edit

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/style"
	"godeep/pkg/panel"
)

// GioOptions connects GioApp to the host filesystem and window lifecycle.
type GioOptions struct {
	ReadFile  func(path string) ([]byte, error)
	WriteFile func(path string, data []byte) error
	Close     func()
}

// GioApp is a Gio desktop code & notes editor with line numbers, basic
// Go/Markdown/JSON/SQL keyword highlighting, Cmd+S save, dirty indicator, and
// JetBrains Mono styling via pkg/panel.
type GioApp struct {
	th   *material.Theme
	opts GioOptions
	path string
	lang Lang

	ed        widget.Editor
	savedText string
	dirty     bool
	status    string
	statusErr bool
	preview   bool
	begun     bool

	saveBtn     widget.Clickable
	modeBtn     widget.Clickable
	scroll      widget.List
	previewList widget.List
}

// NewGioApp creates a Gio desktop editor for filePath using th (which carries
// godeep's JetBrains Mono face and active style palette).
func NewGioApp(th *material.Theme, opts GioOptions, filePath string) *GioApp {
	a := &GioApp{
		th:   th,
		opts: opts,
		path: filePath,
		lang: DetectLang(filePath),
	}
	a.scroll.Axis = layout.Vertical
	a.previewList.Axis = layout.Vertical

	if filePath != "" && opts.ReadFile != nil {
		data, err := opts.ReadFile(filePath)
		switch {
		case err == nil:
			s := strings.ReplaceAll(string(data), "\r\n", "\n")
			a.ed.SetText(s)
			a.savedText = s
		case errors.Is(err, fs.ErrNotExist):
			a.status = "new file"
		default:
			a.status = "read failed: " + err.Error()
			a.statusErr = true
		}
	}
	return a
}

// Closed implements the desktop GioApp lifecycle hook.
func (a *GioApp) Closed() {}

// Path returns the file path currently open in the editor.
func (a *GioApp) Path() string { return a.path }

// Lang returns the detected syntax highlighting language.
func (a *GioApp) Lang() Lang { return a.lang }

// Dirty reports whether the buffer has unsaved edits.
func (a *GioApp) Dirty() bool { return a.dirty }

// Text returns the current editor buffer contents.
func (a *GioApp) Text() string { return a.ed.Text() }

// SetText replaces the editor buffer contents and updates the dirty state.
func (a *GioApp) SetText(s string) {
	a.ed.SetText(s)
	a.dirty = a.ed.Text() != a.savedText
}

// Status returns the current transient status line message.
func (a *GioApp) Status() string { return a.status }

// PreviewMode reports whether the syntax-highlighted reader view is active.
func (a *GioApp) PreviewMode() bool { return a.preview }

// SetPreviewMode switches between editable mode and syntax-highlighted mode.
func (a *GioApp) SetPreviewMode(on bool) { a.preview = on }

// LineCount returns the number of lines in the current buffer (at least 1).
func (a *GioApp) LineCount() int {
	return strings.Count(a.ed.Text(), "\n") + 1
}

// Save writes the current buffer via GioOptions.WriteFile.
func (a *GioApp) Save() error {
	if a.opts.WriteFile == nil {
		err := errors.New("editor is read-only (no WriteFile configured)")
		a.status = err.Error()
		a.statusErr = true
		return err
	}
	if a.path == "" {
		err := errors.New("no file path set")
		a.status = err.Error()
		a.statusErr = true
		return err
	}
	content := a.ed.Text()
	if err := a.opts.WriteFile(a.path, []byte(content)); err != nil {
		a.status = "save failed: " + err.Error()
		a.statusErr = true
		return err
	}
	a.savedText = content
	a.dirty = false
	a.status = fmt.Sprintf("saved %d lines, %d bytes", a.LineCount(), len(content))
	a.statusErr = false
	return nil
}

// Frame draws one frame of the editor and processes keyboard/pointer events.
func (a *GioApp) Frame(gtx layout.Context) {
	if !a.begun {
		a.begun = true
		gtx.Execute(key.FocusCmd{Tag: &a.ed})
	}

	// Global window shortcuts (Cmd+S / Ctrl+S to save, Cmd+W to close).
	event.Op(gtx.Ops, a)
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: "S", Required: key.ModShortcut},
			key.Filter{Name: "S", Required: key.ModCtrl},
			key.Filter{Name: "W", Required: key.ModShortcut},
		)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case "S":
			_ = a.Save()
		case "W":
			if a.opts.Close != nil {
				a.opts.Close()
				return
			}
		}
	}

	// Drain editor events and keep dirty indicator accurate.
	for {
		if _, ok := a.ed.Update(gtx); !ok {
			break
		}
	}
	cur := a.ed.Text()
	if cur != a.savedText {
		a.dirty = true
	} else {
		a.dirty = false
	}

	if a.saveBtn.Clicked(gtx) {
		_ = a.Save()
	}
	if a.modeBtn.Clicked(gtx) {
		a.preview = !a.preview
		if !a.preview {
			gtx.Execute(key.FocusCmd{Tag: &a.ed})
		}
	}

	look := panel.Look(a.th)
	paint.Fill(gtx.Ops, look.Page)

	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.toolbar(gtx, look)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return hrule(gtx, look.Edge)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if a.preview {
				return a.syntaxView(gtx, look, cur)
			}
			return a.editView(gtx, look, cur)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return hrule(gtx, look.Edge)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.statusBar(gtx, look, cur)
		}),
	)
}

func (a *GioApp) toolbar(gtx layout.Context, look style.Look) layout.Dimensions {
	h := gtx.Dp(unit.Dp(38))
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
	paint.FillShape(gtx.Ops, look.Side, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())

	title := "Untitled"
	if a.path != "" {
		title = path.Base(a.path)
	}
	modeLabel := "Highlight"
	if a.preview {
		modeLabel = "Edit"
	}

	return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(a.th, 14, title)
				l.Font.Weight = font.Bold
				l.Color = look.Text
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !a.dirty {
					return layout.Dimensions{}
				}
				return layout.Inset{Left: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return panel.Dot(gtx, look.Accent)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Label(a.th, 11, a.lang.String())
					l.Color = look.Muted
					l.MaxLines = 1
					return l.Layout(gtx)
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: 8}.Layout(gtx, panel.Button(a.th, &a.modeBtn, modeLabel))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if a.dirty {
					return panel.Primary(a.th, &a.saveBtn, "Save")(gtx)
				}
				return panel.Button(a.th, &a.saveBtn, "Save")(gtx)
			}),
		)
	})
}

func (a *GioApp) editView(gtx layout.Context, look style.Look, content string) layout.Dimensions {
	const (
		codeSp = unit.Sp(13)
		lineH  = unit.Sp(19)
	)
	nLines := strings.Count(content, "\n") + 1
	gutterW := gtx.Dp(unit.Dp(50))

	return material.List(a.th, &a.scroll).Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Start}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.lineNumberGutter(gtx, look, gutterW, nLines, codeSp, lineH)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				w := max(1, gtx.Dp(1))
				paint.FillShape(gtx.Ops, look.Edge, clip.Rect{Max: image.Pt(w, gtx.Constraints.Max.Y)}.Op())
				return layout.Dimensions{Size: image.Pt(w, 1)}
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 8, Bottom: 16, Left: 10, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					ed := material.Editor(a.th, &a.ed, "Start typing…")
					ed.TextSize = codeSp
					ed.LineHeight = lineH
					ed.Color = look.Text
					ed.HintColor = look.Muted
					ed.SelectionColor = look.Tint
					return ed.Layout(gtx)
				})
			}),
		)
	})
}

func (a *GioApp) lineNumberGutter(gtx layout.Context, look style.Look, gutterW, nLines int, sp, lh unit.Sp) layout.Dimensions {
	var b strings.Builder
	for i := 1; i <= nLines; i++ {
		if i > 1 {
			b.WriteByte('\n')
		}
		b.WriteString(strconv.Itoa(i))
	}
	gtx.Constraints.Min.X, gtx.Constraints.Max.X = gutterW, gutterW
	return layout.Inset{Top: 8, Bottom: 16, Left: 6, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := material.Label(a.th, sp, b.String())
		l.LineHeight = lh
		l.Alignment = text.End
		l.Color = look.Muted
		return l.Layout(gtx)
	})
}

func (a *GioApp) syntaxView(gtx layout.Context, look style.Look, content string) layout.Dimensions {
	const (
		codeSp = unit.Sp(13)
		lineH  = unit.Sp(19)
	)
	lines := strings.Split(content, "\n")
	gutterW := gtx.Dp(unit.Dp(50))

	return material.List(a.th, &a.previewList).Layout(gtx, len(lines), func(gtx layout.Context, idx int) layout.Dimensions {
		line := strings.ReplaceAll(lines[idx], "\t", "    ")
		toks := HighlightLine(a.lang, line)
		return layout.Inset{Top: 1, Bottom: 1}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X, gtx.Constraints.Max.X = gutterW, gutterW
					return layout.Inset{Left: 6, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						l := material.Label(a.th, codeSp, strconv.Itoa(idx+1))
						l.LineHeight = lineH
						l.Alignment = text.End
						l.Color = look.Muted
						l.MaxLines = 1
						return l.Layout(gtx)
					})
				}),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if len(toks) == 0 {
						l := material.Label(a.th, codeSp, " ")
						l.LineHeight = lineH
						l.MaxLines = 1
						return l.Layout(gtx)
					}
					children := make([]layout.FlexChild, 0, len(toks))
					for _, tok := range toks {
						tok := tok
						children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := material.Label(a.th, codeSp, tok.Text)
							l.LineHeight = lineH
							l.MaxLines = 1
							l.Color = tokenColor(look, tok.Kind)
							if tok.Kind == TokKeyword || tok.Kind == TokHeading {
								l.Font.Weight = font.Bold
							}
							return l.Layout(gtx)
						}))
					}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Baseline}.Layout(gtx, children...)
				}),
			)
		})
	})
}

func (a *GioApp) statusBar(gtx layout.Context, look style.Look, content string) layout.Dimensions {
	h := gtx.Dp(unit.Dp(24))
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
	paint.FillShape(gtx.Ops, look.Side, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())

	left := a.status
	leftColor := look.Muted
	if a.statusErr {
		leftColor = style.Bad
	} else if left == "" {
		if a.path != "" {
			left = a.path
		} else {
			left = "new buffer"
		}
		if a.dirty {
			left += " · Modified"
		}
	}

	line, col := a.ed.CaretPos()
	right := fmt.Sprintf("Ln %d, Col %d · %d lines · %s · Cmd+S Save",
		line+1, col+1, strings.Count(content, "\n")+1, a.lang.String())

	return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, panel.Line(a.th, 11, left, leftColor)),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Rigid(panel.Line(a.th, 11, right, look.Muted)),
		)
	})
}

func tokenColor(look style.Look, k TokenKind) color.NRGBA {
	switch k {
	case TokKeyword, TokHeading:
		return look.Accent
	case TokString:
		return style.Good
	case TokComment:
		return look.Muted
	case TokNumber:
		return style.Warn
	case TokKey:
		return style.Mix(look.Accent, look.Text, 0.7)
	default:
		return look.Text
	}
}

func hrule(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	h := max(1, gtx.Dp(1))
	sz := image.Pt(gtx.Constraints.Max.X, h)
	paint.FillShape(gtx.Ops, c, clip.Rect{Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}
