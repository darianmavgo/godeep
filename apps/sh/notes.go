package sh

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/style"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
)

const (
	notesTitle = "Notes"
	notesKey   = "notes"
)

type noteItem struct {
	ID      int64     `json:"id"`
	Title   string    `json:"title"`
	Body    string    `json:"body"`
	Updated time.Time `json:"updated"`
}

func init() {
	builtins["notes"] = builtin{
		"notes [-text | ls | add TITLE BODY | rm N]: Quick Notes app persisted in godeep.db and indexed in Spotlight",
		notesCmd,
	}
}

func searchNotes(list []noteItem, q string) []noteItem {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return list
	}
	var out []noteItem
	for _, n := range list {
		if strings.Contains(strings.ToLower(n.Title+" "+n.Body), q) {
			out = append(out, n)
		}
	}
	return out
}

func loadNotes(ctx context.Context, env Env) ([]noteItem, error) {
	return changePref(ctx, env, notesKey, []noteItem(nil), nil)
}

func saveNotes(ctx context.Context, env Env, list []noteItem) error {
	_, err := changePref(ctx, env, notesKey, []noteItem(nil), func(dst *[]noteItem) error {
		*dst = list
		return nil
	})
	return err
}

func notesCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "ls", "-text":
			list, err := loadNotes(ctx, env)
			if err != nil {
				return err
			}
			if len(list) == 0 {
				fmt.Fprintln(env.out(), "no notes")
				return nil
			}
			now := deskNow(env)
			for i, n := range list {
				fmt.Fprintf(env.out(), "%2d  %-10s  %s — %s\n", i+1, ago(now, n.Updated), n.Title, singleLinePreview(n.Body, 48))
			}
			return nil
		case "add":
			if len(args) < 2 {
				return fmt.Errorf("usage: notes add TITLE [BODY...]")
			}
			list, _ := loadNotes(ctx, env)
			now := deskNow(env)
			n := noteItem{ID: now.UnixNano(), Title: args[1], Body: strings.Join(args[2:], " "), Updated: now}
			list = append([]noteItem{n}, list...)
			if err := saveNotes(ctx, env, list); err != nil {
				return err
			}
			fmt.Fprintf(env.out(), "saved note %q\n", n.Title)
			return nil
		case "rm":
			if len(args) != 2 {
				return fmt.Errorf("usage: notes rm N")
			}
			idx, err := strconv.Atoi(args[1])
			if err != nil || idx < 1 {
				return fmt.Errorf("notes: invalid number %q", args[1])
			}
			list, err := loadNotes(ctx, env)
			if err != nil {
				return err
			}
			if idx > len(list) {
				return fmt.Errorf("notes: no note %d", idx)
			}
			list = append(list[:idx-1], list[idx:]...)
			return saveNotes(ctx, env, list)
		default:
			return fmt.Errorf("usage: notes [-text | ls | add TITLE BODY | rm N]")
		}
	}
	if env.OpenGio != nil {
		return env.OpenGio(ctx, notesTitle, newNotesApp(env))
	}
	return notesCmd(ctx, env, nil, []string{"ls"})
}

func (dk *desktop) openNotes(_ context.Context) {
	_ = dk.openGioIn(notesTitle, func(ctx context.Context, scale int) (*wm.Window, error) {
		sz := dk.m.Size()
		w := min(720*scale, max(440, sz.X-40))
		h := min(480*scale, max(320, sz.Y-60))
		return dk.m.NewWindow(ctx, notesTitle, w, h)
	}, newNotesApp(dk.env))
}

type notesApp struct {
	env   Env
	th    *material.Theme
	close func()
	ctx   context.Context
	wake  chan struct{}

	mu         sync.Mutex
	notes      []noteItem
	selID      int64
	note       string
	askDelete  bool
	searchEd   widget.Editor
	titleEd    widget.Editor
	bodyEd     widget.Editor
	list       widget.List
	clicks     []widget.Clickable
	newB       widget.Clickable
	saveB      widget.Clickable
	delB       widget.Clickable
	sheetNoB   widget.Clickable
	sheetYesB  widget.Clickable
	loadedOnce bool
}

func newNotesApp(env Env) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		a := &notesApp{env: env, th: th, close: close, ctx: context.Background(), wake: make(chan struct{}, 1)}
		a.searchEd.SingleLine = true
		a.titleEd.SingleLine = true
		a.list.Axis = layout.Vertical
		return a
	}
}

func (a *notesApp) Closed()               {}
func (a *notesApp) Wake() <-chan struct{} { return a.wake }
func (a *notesApp) Window(ctx context.Context, _ *proc.Proc, _ *wm.Window) {
	a.ctx = ctx
	a.load()
}

func (a *notesApp) load() {
	list, _ := loadNotes(a.ctx, a.env)
	a.mu.Lock()
	a.notes = list
	if !a.loadedOnce {
		a.loadedOnce = true
		if len(list) > 0 {
			a.selID = list[0].ID
			a.titleEd.SetText(list[0].Title)
			a.bodyEd.SetText(list[0].Body)
		}
	}
	a.mu.Unlock()
}

func (a *notesApp) selectNote(n noteItem) {
	a.selID = n.ID
	a.titleEd.SetText(n.Title)
	a.bodyEd.SetText(n.Body)
	a.note = ""
}

func (a *notesApp) Frame(gtx layout.Context) {
	th := a.th
	l := panel.Look(th)
	paint.Fill(gtx.Ops, l.Page)

	a.mu.Lock()
	all := append([]noteItem(nil), a.notes...)
	a.mu.Unlock()
	shown := searchNotes(all, a.searchEd.Text())
	if len(a.clicks) < len(shown) {
		a.clicks = append(a.clicks, make([]widget.Clickable, len(shown)-len(a.clicks))...)
	}

	if a.askDelete {
		if a.sheetNoB.Clicked(gtx) {
			a.askDelete = false
		}
		if a.sheetYesB.Clicked(gtx) {
			a.askDelete = false
			var next []noteItem
			for _, n := range all {
				if n.ID != a.selID {
					next = append(next, n)
				}
			}
			_ = saveNotes(a.ctx, a.env, next)
			a.mu.Lock()
			a.notes = next
			a.mu.Unlock()
			if len(next) > 0 {
				a.selectNote(next[0])
			} else {
				a.selID = 0
				a.titleEd.SetText("")
				a.bodyEd.SetText("")
			}
		}
	} else {
		for i, n := range shown {
			if a.clicks[i].Clicked(gtx) {
				a.selectNote(n)
			}
		}
		if a.newB.Clicked(gtx) {
			now := deskNow(a.env)
			n := noteItem{ID: now.UnixNano(), Title: "Untitled Note", Body: "", Updated: now}
			all = append([]noteItem{n}, all...)
			_ = saveNotes(a.ctx, a.env, all)
			a.mu.Lock()
			a.notes = all
			a.mu.Unlock()
			a.selectNote(n)
		}
		if a.saveB.Clicked(gtx) {
			title := strings.TrimSpace(a.titleEd.Text())
			if title == "" {
				title = "Untitled Note"
			}
			body := a.bodyEd.Text()
			now := deskNow(a.env)
			found := false
			for i := range all {
				if all[i].ID == a.selID {
					all[i].Title, all[i].Body, all[i].Updated = title, body, now
					found = true
					break
				}
			}
			if !found {
				id := now.UnixNano()
				all = append([]noteItem{{ID: id, Title: title, Body: body, Updated: now}}, all...)
				a.selID = id
			}
			if err := saveNotes(a.ctx, a.env, all); err == nil {
				a.mu.Lock()
				a.notes = all
				a.mu.Unlock()
				a.note = "Saved"
			} else {
				a.note = err.Error()
			}
		}
		if a.delB.Clicked(gtx) && a.selID != 0 {
			a.askDelete = true
		}
	}

	layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return panel.Sidebar(gtx, th, 210, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(10).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, panel.Title(th, notesTitle)),
								layout.Rigid(panel.Primary(th, &a.newB, "+")),
							)
						}),
						layout.Rigid(layout.Spacer{Height: 8}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return panel.Field(gtx, th, &a.searchEd, "Search notes…")
						}),
						layout.Rigid(layout.Spacer{Height: 8}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							if len(shown) == 0 {
								return panel.Line(th, 12, "No notes yet.", l.Muted)(gtx)
							}
							return material.List(th, &a.list).Layout(gtx, len(shown), func(gtx layout.Context, i int) layout.Dimensions {
								n := shown[i]
								return panel.Row(gtx, th, &a.clicks[i], n.ID == a.selID, func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(th, 13, n.Title)
											lbl.Font.Weight = font.Medium
											lbl.MaxLines = 1
											return lbl.Layout(gtx)
										}),
										layout.Rigid(panel.Line(th, 11, singleLinePreview(n.Body, 28), l.Muted)),
									)
								})
							})
						}),
					)
				})
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(14).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return panel.Field(gtx, th, &a.titleEd, "Note title")
							}),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(panel.Primary(th, &a.saveB, "Save")),
							layout.Rigid(layout.Spacer{Width: 6}.Layout),
							layout.Rigid(panel.Danger(th, &a.delB, "Delete")),
						)
					}),
					layout.Rigid(layout.Spacer{Height: 8}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
							ed := material.Editor(th, &a.bodyEd, "Write your note…")
							ed.TextSize = 14
							ed.HintColor = l.Muted
							return ed.Layout(gtx)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if a.note == "" {
							return layout.Dimensions{}
						}
						return layout.Inset{Top: 6}.Layout(gtx, panel.Line(th, 12, a.note, style.Good))
					}),
				)
			})
		}),
	)

	if a.askDelete {
		panel.Sheet(gtx, th, "Delete Note?", "This note will be permanently removed from godeep.db.", &a.sheetNoB, &a.sheetYesB, "Cancel", "Delete", true)
	}
}
