package gomiumgio

import (
	"context"
	"image"
	"image/color"
	"log"
	"path/filepath"

	"gioui.org/layout"

	"github.com/darianmavgo/gomium/web/devtools"
)

// folders are how the developer tools come to folders of the computer, for local overrides
// and the workspace; nil where nobody can choose one.
func (t *toolsView) folders() *devtools.Folders {
	opt := &t.of.opt
	if opt.ChooseFolder == nil || opt.OpenFolder == nil {
		return nil
	}
	return &devtools.Folders{
		Pick: func(done func(string)) {
			t.files.do(func(ctx context.Context) {
				at, err := opt.ChooseFolder(ctx)
				if err != nil {
					log.Printf("gomium: a folder for the developer tools: %v", err)
				}
				done(at)
			})
		},
		Allow: func(at string, done func(bool)) {
			t.files.do(func(ctx context.Context) { done(t.of.askFolder(ctx, at)) })
		},
		Open: opt.OpenFolder,
		Path: func(folder, name string) string { return filepath.Join(folder, filepath.FromSlash(name)) },
		Go:   func(fn func(context.Context)) { opt.Go("gomium-devtools", func() { fn(t.tab.ctx) }) },
	}
}

// askFolder asks the person whether the developer tools may read and write a folder, each
// time that one is chosen.
func (w *Tab) askFolder(ctx context.Context, at string) bool {
	q := &question{folder: at, waiting: 1, done: make(chan struct{})}
	mu := &w.win.answers.mu
	mu.Lock()
	w.asked.list = append(w.asked.list, q)
	mu.Unlock()
	w.poke()
	select {
	case <-q.done:
		return q.allowed
	case <-ctx.Done():
	case <-w.ctx.Done():
	}
	w.unask(q)
	return false
}

// folderQuestion draws Chromium's CreateDirectoryPermissionDialog.
func (w *Tab) folderQuestion(gtx layout.Context, folder string) {
	a := &w.asked
	w.bubble(gtx, &a.at, 448, func(gtx layout.Context, width int, at map[string]image.Rectangle) int {
		pad, x0, btn := gtx.Dp(16), gtx.Dp(28), gtx.Dp(36)
		bg, ink := w.tonal()
		y := pad + w.wrapped(gtx, "Let DevTools edit files?", 16, image.Pt(pad, pad), width-2*pad-x0) + gtx.Dp(12)
		w.win.iconButton(gtx, &a.closeBtn, image.Rect(width-gtx.Dp(12)-x0, gtx.Dp(12), width-gtx.Dp(12), gtx.Dp(12)+x0), "close", 16, x0/2, color.NRGBA{}, w.pal.icon, true)
		y += w.wrapped(gtx, "DevTools will be able to edit files in "+filepath.Base(folder), 13, image.Pt(pad, y), width-2*pad) + gtx.Dp(16)
		w.answerButtons(gtx, at, [2]string{"Cancel", "Allow"}, width-pad, y, btn, bg, ink)
		return y + btn + pad
	})
}
