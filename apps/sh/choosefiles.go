package sh

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"path"
	"slices"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/pkg/panel"
	"github.com/darianmavgo/gomium/web/content"
)

// The dialog to choose files for a page: the Files window with Open and Cancel.
// It only shows what is there; it changes nothing.

const (
	chooseTitle = "Open"
	chooseMost  = 512 << 20 // of files at once: a page has them in memory
	fFootH      = 60
)

var errChosenFile = errors.New("a chosen file can't be read") // the page is told no path

// filePick is what a Files window is asked to choose.
type filePick struct {
	content.FileAsk
	any    bool // every file shows, not only those that are asked for
	answer chan []string

	openB, cancelB, anyB widget.Clickable
}

func (k *filePick) says(paths []string) {
	select {
	case k.answer <- paths:
	default:
	}
}

// takes reports whether a file is one of those that are asked for.
func (k *filePick) takes(name string) bool {
	name = strings.ToLower(name)
	return k.any || len(k.Ends) == 0 || slices.ContainsFunc(k.Ends, func(end string) bool { return strings.HasSuffix(name, "."+end) })
}

// fileChooser is the dialog of the desktop that env has, or nil without one.
func fileChooser(env Env) content.ChooseFilesFunc {
	if env.desk == nil {
		return nil
	}
	return func(ctx context.Context, ask content.FileAsk) ([]content.ChosenFile, error) {
		paths, err := env.desk.choosePaths(ctx, ask)
		if err != nil {
			return nil, err
		}
		return readChosen(ctx, env, paths)
	}
}

func (dk *desktop) choosePaths(ctx context.Context, ask content.FileAsk) ([]string, error) {
	at := "/Volumes/GODEEPDATA/Downloads"
	if v, rel, err := openPath(ctx, dk.env, at); err != nil {
		at = "/"
	} else if fi, err := fs.Stat(v, rel); err != nil || !fi.IsDir() {
		at = "/Volumes/GODEEPDATA"
	}
	k := &filePick{FileAsk: ask, answer: make(chan []string, 1)}
	stop := make(chan func(), 1)
	if err := dk.openGioSized(chooseTitle, image.Pt(860, 560), func(th *material.Theme, close func()) GioApp {
		stop <- close
		return newFilePick(dk.env, at, dk, k)(th, close)
	}); err != nil {
		return nil, err
	}
	select {
	case paths := <-k.answer:
		return paths, nil
	case <-ctx.Done(): // the page is gone
		select {
		case close := <-stop:
			close()
		default:
		}
		return nil, nil
	}
}

func newFilePick(env Env, at string, dk *desktop, k *filePick) func(*material.Theme, func()) GioApp {
	mk := newFilesApp(env, at, dk)
	return func(th *material.Theme, close func()) GioApp {
		a := mk(th, close).(*filesApp)
		a.pick = k
		return a
	}
}

func readChosen(ctx context.Context, env Env, paths []string) (out []content.ChosenFile, err error) {
	size := int64(0)
	for _, p := range paths {
		v, rel, err := openPath(ctx, env, p)
		if err != nil {
			return nil, errChosenFile
		}
		st, err := fs.Stat(v, rel)
		if err != nil {
			return nil, errChosenFile
		}
		if size += st.Size(); size > chooseMost {
			return nil, fmt.Errorf("the chosen files have more than %d MB", chooseMost>>20)
		}
		data, err := fs.ReadFile(v, rel)
		if err != nil {
			return nil, errChosenFile
		}
		out = append(out, content.ChosenFile{Name: path.Base(p), Modified: st.ModTime().UnixMilli(), Data: data, Path: p})
	}
	return out, nil
}

// deleteFile deletes one file for good.
func deleteFile(ctx context.Context, env Env, p string) error {
	w, rel, err := writable(ctx, env, p)
	if err != nil {
		return err
	}
	return w.Remove(rel)
}

// choose ends the dialog with the chosen files, or opens the chosen folder.
func (a *filesApp) choosePicked() {
	rows := a.chosen()
	if i := slices.IndexFunc(rows, func(r fileRow) bool { return r.dir }); i >= 0 {
		if len(rows) == 1 {
			a.goTo(a.full(rows[i].name))
		}
		return
	}
	if len(rows) == 0 {
		return
	}
	a.pick.says(a.chosenPaths())
	a.close()
}

func (a *filesApp) cancelPick() {
	a.pick.says(nil)
	a.close()
}

// pickFoot is the dialog's buttons, under the list.
func (a *filesApp) pickFoot(gtx layout.Context) layout.Dimensions {
	k := a.pick
	if k.cancelB.Clicked(gtx) {
		a.cancelPick()
	}
	if k.openB.Clicked(gtx) {
		a.choosePicked()
	}
	if k.anyB.Clicked(gtx) {
		k.any = !k.any
		a.sel = map[string]bool{}
		a.reload()
	}
	return fixed(gtx, fFootH, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: fPad, Right: fPad}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			var kids []layout.FlexChild
			if len(k.Ends) > 0 {
				label := "All Files"
				if k.any {
					label = k.About
				}
				kids = append(kids, layout.Rigid(panel.Button(a.th, &k.anyB, label)))
			}
			what := ""
			if n := len(a.chosen()); n == 1 {
				what = a.chosen()[0].name
			} else if n > 1 {
				what = fmt.Sprintf("%d files", n)
			}
			kids = append(kids, layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, panel.Line(a.th, 13, what, panel.Muted(a.th))),
				layout.Rigid(panel.Button(a.th, &k.cancelB, "Cancel")),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(panel.Primary(a.th, &k.openB, "Open")))
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
		})
	})
}
