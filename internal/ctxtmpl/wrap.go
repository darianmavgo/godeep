package ctxtmpl

import (
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sync"
	"text/template"
)

// Set is the shared body of each package's Template, the way html/template
// wraps text/template: a text/template whose set is escaped once, on the
// first Execute, and can't be changed after that.
type Set struct {
	Lang Lang
	Esc  template.FuncMap // the escapers Lang names

	mu      sync.Mutex
	escaped bool
	err     error
}

// NewText is text/template.New with the escapers installed.
func (s *Set) NewText(name string) *template.Template {
	return template.New(name).Funcs(s.Esc)
}

// Escape escapes t's set once; later calls return the first result.
func (s *Set) Escape(t *template.Template) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.escaped {
		s.err = Escape(t, s.Lang)
		s.escaped = true
	}
	return s.err
}

// Escaped reports whether the set was escaped (and may no longer change).
func (s *Set) Escaped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.escaped
}

// Execute escapes, then runs the template named name ("": t itself).
func (s *Set) Execute(t *template.Template, w io.Writer, name string, data any) error {
	if err := s.Escape(t); err != nil {
		return err
	}
	if name == "" {
		return t.Execute(w, data)
	}
	return t.ExecuteTemplate(w, name, data)
}

// CheckMutable is the error for changing a set after it was executed.
func (s *Set) CheckMutable(op string) error {
	if s.Escaped() {
		return fmt.Errorf("%s: cannot %s after the template was executed", s.Lang.Name, op)
	}
	return nil
}

// ReadFiles returns the files' names (base names, like text/template) and
// texts, from fsys or the OS when fsys is nil.
func ReadFiles(fsys fs.FS, patterns []string, glob bool) (names, texts []string, err error) {
	var files []string
	if glob {
		for _, p := range patterns {
			var m []string
			if fsys != nil {
				m, err = fs.Glob(fsys, p)
			} else {
				m, err = filepath.Glob(p)
			}
			if err != nil {
				return nil, nil, err
			}
			if len(m) == 0 {
				return nil, nil, fmt.Errorf("template: pattern matches no files: %#q", p)
			}
			files = append(files, m...)
		}
	} else {
		files = patterns
	}
	if len(files) == 0 {
		return nil, nil, fmt.Errorf("template: no files named")
	}
	for _, f := range files {
		var b []byte
		if fsys != nil {
			b, err = fs.ReadFile(fsys, f)
		} else {
			b, err = readOS(f)
		}
		if err != nil {
			return nil, nil, err
		}
		names = append(names, filepath.Base(f))
		texts = append(texts, string(b))
	}
	return names, texts, nil
}
