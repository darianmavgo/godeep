package sh

import (
	"context"
	"fmt"
	"image"
	"slices"
	"sync"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/block"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
)

const diskUtilTitle = "Disk Utility"

func init() {
	builtins["diskutil"] = builtin{
		"diskutil [-text]: macOS-style Disk Utility (volumes, disks, partitions, and capacity)",
		diskUtilCmd,
	}
}

type diskUtilItem struct {
	name    string
	kind    string
	mount   string
	fsType  string
	label   string
	mode    string
	total   int64
	free    int64
	hasCap  bool
	parts   []string
}

func gatherDiskUtilItems(ctx context.Context, env Env) []diskUtilItem {
	var out []diskUtilItem
	if env.FS != nil {
		for _, name := range env.FS.Names(ctx) {
			v, err := env.FS.Open(ctx, name)
			if err != nil {
				continue
			}
			mode := "Read-Only"
			if vfs.IsWritable(v) {
				mode = "Read-Write"
			}
			it := diskUtilItem{
				name:   name,
				kind:   "Volume",
				mount:  vfs.MountPoint(name),
				fsType: v.Type(),
				label:  v.Label(),
				mode:   mode,
			}
			if s, ok := v.(interface {
				Space() (total, free int64, err error)
			}); ok {
				if t, f, err := s.Space(); err == nil && t > 0 {
					it.total, it.free, it.hasCap = t, f, true
				}
			}
			out = append(out, it)
		}
	}
	all := disks(env)
	names := make([]string, 0, len(all))
	for n := range all {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		d := all[n]
		sz := block.Size(d)
		it := diskUtilItem{
			name:   n,
			kind:   "Physical Disk",
			total:  sz,
			hasCap: sz > 0,
		}
		if parts, scheme, err := block.Partitions(ctx, d); err == nil {
			it.fsType = scheme
			for _, p := range parts {
				it.parts = append(it.parts, fmt.Sprintf("%sp%d (%s) %s %s", n, p.Index, size(block.Size(p)), p.Type, p.Name))
			}
		}
		out = append(out, it)
	}
	return out
}

func diskUtilCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	wantText := len(args) > 0 && args[0] == "-text"
	if !wantText && env.OpenGio != nil {
		return env.OpenGio(ctx, diskUtilTitle, newDiskUtilApp(env))
	}
	items := gatherDiskUtilItems(ctx, env)
	for _, it := range items {
		capStr := ""
		if it.hasCap {
			capStr = " · " + size(it.total)
			if it.kind == "Volume" {
				capStr += fmt.Sprintf(" (%s free)", size(it.free))
			}
		}
		fmt.Fprintf(env.out(), "%-14s %-16s %s%s\n", it.kind, it.name, it.fsType, capStr)
	}
	return nil
}

func (dk *desktop) openDiskUtil(_ context.Context) {
	_ = dk.openGioIn(diskUtilTitle, func(ctx context.Context, scale int) (*wm.Window, error) {
		sz := dk.m.Size()
		w := min(700*scale, max(440, sz.X-40))
		h := min(460*scale, max(320, sz.Y-60))
		return dk.m.NewWindow(ctx, diskUtilTitle, w, h)
	}, newDiskUtilApp(dk.env))
}

type diskUtilApp struct {
	env   Env
	th    *material.Theme
	close func()
	ctx   context.Context
	wake  chan struct{}

	mu     sync.Mutex
	items  []diskUtilItem
	sel    int
	list   widget.List
	clicks []widget.Clickable
	refB   widget.Clickable
}

func newDiskUtilApp(env Env) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		a := &diskUtilApp{env: env, th: th, close: close, ctx: context.Background(), wake: make(chan struct{}, 1)}
		a.list.Axis = layout.Vertical
		return a
	}
}

func (a *diskUtilApp) Closed()               {}
func (a *diskUtilApp) Wake() <-chan struct{} { return a.wake }
func (a *diskUtilApp) Window(ctx context.Context, _ *proc.Proc, _ *wm.Window) {
	a.ctx = ctx
	a.refresh()
}

func (a *diskUtilApp) refresh() {
	items := gatherDiskUtilItems(a.ctx, a.env)
	a.mu.Lock()
	a.items = items
	if a.sel >= len(items) {
		a.sel = 0
	}
	a.mu.Unlock()
}

func (a *diskUtilApp) Frame(gtx layout.Context) {
	th := a.th
	l := panel.Look(th)
	paint.Fill(gtx.Ops, l.Page)

	a.mu.Lock()
	items := append([]diskUtilItem(nil), a.items...)
	a.mu.Unlock()
	if len(a.clicks) < len(items) {
		a.clicks = append(a.clicks, make([]widget.Clickable, len(items)-len(a.clicks))...)
	}
	for i := range items {
		if a.clicks[i].Clicked(gtx) {
			a.sel = i
		}
	}
	if a.refB.Clicked(gtx) {
		a.refresh()
	}

	layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return panel.Sidebar(gtx, th, 220, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(10).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, panel.Title(th, diskUtilTitle)),
								layout.Rigid(panel.Button(th, &a.refB, "↻")),
							)
						}),
						layout.Rigid(layout.Spacer{Height: 8}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return material.List(th, &a.list).Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
								it := items[i]
								return panel.Row(gtx, th, &a.clicks[i], i == a.sel, func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(th, 13, it.name)
											lbl.Font.Weight = font.Medium
											lbl.MaxLines = 1
											return lbl.Layout(gtx)
										}),
										layout.Rigid(panel.Line(th, 11, it.kind, l.Muted)),
									)
								})
							})
						}),
					)
				})
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(items) == 0 {
				return layout.Center.Layout(gtx, panel.Line(th, 13, "No disks or volumes found.", l.Muted))
			}
			it := items[a.sel]
			return layout.UniformInset(18).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				rows := []layout.FlexChild{
					layout.Rigid(panel.Title(th, it.name)),
					layout.Rigid(panel.Line(th, 12, it.kind, l.Muted)),
					layout.Rigid(layout.Spacer{Height: 12}.Layout),
				}
				if it.hasCap && it.total > 0 {
					used := it.total - it.free
					frac := float32(used) / float32(it.total)
					if it.kind == "Physical Disk" {
						frac = 1
					}
					rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := fmt.Sprintf("Total: %s", size(it.total))
									if it.kind == "Volume" {
										lbl = fmt.Sprintf("Used: %s of %s (%s free)", size(used), size(it.total), size(it.free))
									}
									return panel.Line(th, 12, lbl, l.Text)(gtx)
								}),
								layout.Rigid(layout.Spacer{Height: 8}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									w := gtx.Constraints.Max.X
									h := gtx.Dp(12)
									panel.Rounded(gtx, image.Rect(0, 0, w, h), 6, l.Control)
									uw := int(float32(w) * min(1, max(0, frac)))
									if uw > 0 {
										panel.Rounded(gtx, image.Rect(0, 0, uw, h), 6, l.Accent)
									}
									return layout.Dimensions{Size: image.Pt(w, h)}
								}),
							)
						})
					}))
					rows = append(rows, layout.Rigid(layout.Spacer{Height: 10}.Layout))
				}
				kv := func(k, v string) {
					if v == "" {
						v = "—"
					}
					rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{}.Layout(gtx,
								layout.Rigid(column(120, panel.Line(th, 12, k, l.Muted))),
								layout.Flexed(1, panel.Line(th, 12, v, l.Text)),
							)
						})
					}))
				}
				kv("Filesystem", it.fsType)
				kv("Mount Point", it.mount)
				kv("Label", it.label)
				kv("Mode", it.mode)
				if len(it.parts) > 0 {
					rows = append(rows, layout.Rigid(panel.Head(th, "Partitions")))
					for _, p := range it.parts {
						p := p
						rows = append(rows, layout.Rigid(panel.Line(th, 12, p, l.Text)))
					}
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		}),
	)
}
