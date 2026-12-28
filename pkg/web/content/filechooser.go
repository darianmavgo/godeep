package content

import (
	"io/fs"
	"path/filepath"
	"slices"
	"sync"

	"github.com/darianmavgo/gomium/web/dom"
)

// FileChooser is the file dialog of a field, for who takes it instead of the person.
type FileChooser struct {
	Page            *Page // that has Node
	Node            *dom.Node
	Several, Folder bool

	mu     sync.Mutex
	takers int
	done   func(paths []string, told bool)
}

// Choose answers with the files at these paths, or with those in the folder that a Folder
// asks for; none is as if the person closed the dialog. Only the first answer counts. Any
// goroutine may call it.
func (c *FileChooser) Choose(paths ...string) { c.end(paths, true) }

// Drop ends it without a word to the page.
func (c *FileChooser) Drop() { c.end(nil, false) }

// Leave is for a taker that will not answer any more: once all have gone it is closed.
func (c *FileChooser) Leave() {
	c.mu.Lock()
	c.takers--
	last := c.takers == 0
	c.mu.Unlock()
	if last {
		c.Choose()
	}
}

// Open reports whether nobody has answered.
func (c *FileChooser) Open() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.done != nil
}

func (c *FileChooser) end(paths []string, told bool) {
	c.mu.Lock()
	done := c.done
	c.done = nil
	c.mu.Unlock()
	if done != nil {
		done(paths, told)
	}
}

// fileTakers are who hears of the file dialogs of a page and of the frames in it.
type fileTakers struct {
	mu sync.Mutex
	l  []*func(*FileChooser) bool
}

// TakeFiles has fn told of each file dialog that is about to open in p, on the goroutine of
// the page with the field, until stop is called. fn reports whether it answers instead of
// the person.
func (p *Page) TakeFiles(fn func(*FileChooser) bool) (stop func()) {
	t := &p.outermost().fileTakers
	t.mu.Lock()
	defer t.mu.Unlock()
	t.l = append(slices.Clone(t.l), &fn)
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.l = slices.DeleteFunc(slices.Clone(t.l), func(o *func(*FileChooser) bool) bool { return o == &fn })
	}
}

// takesFiles reports whether someone answers for the person at the field n.
func (p *Page) takesFiles(n *dom.Node) bool {
	t := &p.outermost().fileTakers
	t.mu.Lock()
	l := t.l
	t.mu.Unlock()
	if len(l) == 0 {
		return false
	}
	rt := p.Runtime
	c := &FileChooser{Page: p, Node: n, Folder: n.HasAttr("webkitdirectory")}
	c.Several = n.HasAttr("multiple") && !c.Folder
	was := p.choosing
	p.choosing = true
	c.takers = 1 // until all have heard of it
	c.done = func(paths []string, told bool) {
		rt.Post(func() {
			if p.choosing = false; !told {
				return
			}
			if c.Folder && len(paths) == 1 {
				paths = filesIn(paths[0])
			}
			if len(paths) == 0 { // the page hears that nothing was chosen
				_, _ = rt.Call("__filesChosen", p.JSDOM.ID(n))
				p.Changed()
				return
			}
			if err := p.PutFiles(n, paths); err != nil {
				p.AddConsole("error", err.Error())
			}
		})
	}
	taken := false
	for _, fn := range l {
		if (*fn)(c) {
			taken = true
			c.mu.Lock()
			c.takers++
			c.mu.Unlock()
		}
	}
	if !taken {
		c.mu.Lock()
		c.done = nil
		c.mu.Unlock()
		p.choosing = was
		return false
	}
	c.Leave()
	return true
}

// filesIn are the files in a folder and in those in it.
func filesIn(folder string) (l []string) {
	_ = filepath.WalkDir(folder, func(at string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			l = append(l, at)
		}
		return nil // one that can't be read is left out
	})
	return l
}
