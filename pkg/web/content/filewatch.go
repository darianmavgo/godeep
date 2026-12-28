package content

import (
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"godeep/pkg/web/dom"
)

// FileWatch is a client of the developer tools that takes the file dialogs of a page.
type FileWatch struct {
	Mode   string // "handle": it answers, "cancel": nobody chooses, "": the page waits for nothing
	Cancel bool   // without a mode: the page hears that nobody has chosen
	Opened func(FileDialog)
}

// FileDialog is one that isn't shown.
type FileDialog struct {
	Field   *dom.Node
	Several bool
	ID      string // for AnswerFiles; "": it has its answer
}

// takenFiles is the dialog that waits for a client.
type takenFiles struct {
	id    string
	page  *Page
	field *dom.Node
}

func (p *Page) root() *Page {
	for p.frameOf != nil {
		p = p.frameOf
	}
	return p
}

// FileWatches are the clients that take the file dialogs of p and its frames.
func (p *Page) FileWatches() []*FileWatch { return p.root().fileWatches }

// WatchFiles has w take them until UnwatchFiles.
func (p *Page) WatchFiles(w *FileWatch) {
	if r := p.root(); !slices.Contains(r.fileWatches, w) {
		r.fileWatches = append(r.fileWatches, w)
	}
}

// UnwatchFiles ends that. A dialog that nobody can answer any more is cancelled.
func (p *Page) UnwatchFiles(w *FileWatch) {
	r := p.root()
	r.fileWatches = slices.DeleteFunc(r.fileWatches, func(o *FileWatch) bool { return o == w })
	if !slices.ContainsFunc(r.fileWatches, func(o *FileWatch) bool { return o.Mode == "handle" }) {
		r.filesPut(nil)
	}
}

// filesTaken gives the dialog of the field n to the clients, if there are any.
func (p *Page) filesTaken(n *dom.Node) bool {
	r := p.root()
	watches := slices.Clone(r.fileWatches)
	if len(watches) == 0 {
		return false
	}
	d := FileDialog{Field: n, Several: n.HasAttr("multiple")}
	cancels := slices.ContainsFunc(watches, func(w *FileWatch) bool { return w.Mode == "cancel" || w.Mode == "" && w.Cancel })
	if !cancels && watches[0].Mode != "" {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		d.ID = fmt.Sprintf("%X", b)
		r.filesPut(nil)
		p.choosing, r.fileAsked = true, &takenFiles{d.ID, p, n}
	}
	for _, w := range watches {
		w.Opened(d)
	}
	if cancels {
		_, _ = p.Runtime.Call("__filesChosen", p.JSDOM.ID(n))
		p.Changed()
	}
	return true
}

// AnswerFiles answers a dialog with the files at these paths, or with none if nobody chooses.
func (p *Page) AnswerFiles(id string, paths []string) error {
	r := p.root()
	switch {
	case r.fileAsked == nil:
		return errors.New("No file chooser dialog is open")
	case r.fileAsked.id != id:
		return errors.New("Invalid file chooser requestId")
	}
	r.filesPut(paths)
	return nil
}

func (p *Page) filesPut(paths []string) {
	t := p.fileAsked
	if t == nil {
		return
	}
	p.fileAsked, t.page.choosing = nil, false
	if t.page.Runtime == nil {
		return
	}
	t.page.Runtime.Post(func() {
		if len(paths) > 0 {
			_ = t.page.PutFiles(t.field, paths)
			return
		}
		_, _ = t.page.Runtime.Call("__filesChosen", t.page.JSDOM.ID(t.field))
		t.page.Changed()
	})
}

// FilePath is path as a client may name a file (ParseDevToolsFileChooserPath).
func FilePath(path string) (string, error) {
	windows := filepath.Separator == '\\'
	at := filepath.FromSlash(path)
	switch {
	case strings.Contains(path, "\x00"):
		return "", errors.New("Paths must not contain null characters")
	case !filepath.IsAbs(at):
		return "", errors.New("Paths must be absolute")
	case windows && (strings.HasPrefix(at, `\\?\`) || strings.HasPrefix(at, `\\.\`)):
		return "", errors.New(`Paths must not start with '\\?\' or '\\.\'`)
	}
	parts := strings.Split(strings.TrimPrefix(at, filepath.VolumeName(at)), string(filepath.Separator))
	if slices.Contains(parts, ".") || slices.Contains(parts, "..") {
		return "", errors.New("Paths must not contain '.' or '..' components")
	}
	for _, part := range parts {
		switch {
		case !windows || part == "":
		case strings.Contains(part, ":"):
			return "", errors.New("Paths must not contain ':' outside of the drive letter")
		case strings.HasSuffix(part, ".") || strings.HasSuffix(part, " "):
			return "", errors.New("Paths must not contain components that end with '.' or ' '")
		}
	}
	return at, nil
}
