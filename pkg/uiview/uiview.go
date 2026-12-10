// Package uiview is how godeep gives a native UI everything it shows. A
// View is godeep's: its data, its templates (one per markup a UI loads:
// xaml/template for Windows, qml/template for Qt, swiftui/template for
// macOS and iOS) and what each input means. A UI asks for a view in its
// format and gets the whole document once; after that Watch sends patches
// to components by id (pkg/uitree) when the data changes, so the UI
// updates them in place. What the person does comes back as Input: an id,
// an event and a value, never a command; the View decides what it does.
package uiview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"godeep/pkg/uitree"
	qml "godeep/qml/template"
	swiftui "godeep/swiftui/template"
	xaml "godeep/xaml/template"
)

// Formats are the markups a UI may ask for, with their parsers.
var Formats = map[string]func(string) (*uitree.Node, error){
	"xaml":    xaml.ParseDoc,
	"qml":     qml.ParseDoc,
	"swiftui": swiftui.ParseDoc,
}

// Executer is a parsed template of any of the three packages.
type Executer interface {
	Execute(w io.Writer, data any) error
}

// View is one screen a UI can show.
type View struct {
	Name      string
	Templates map[string]Executer // by format
	// Data is the view's data now.
	Data func(ctx context.Context) (any, error)
	// Input handles what the person did to component id; the line it
	// returns is shown to them ("" for none).
	Input func(ctx context.Context, id, event, value string) (string, error)
}

// Render executes the view's template for format on data.
func (v *View) Render(format string, data any) (string, *uitree.Node, error) {
	t, ok := v.Templates[format]
	if !ok {
		return "", nil, fmt.Errorf("uiview: %s has no %s template", v.Name, format)
	}
	parse := Formats[format]
	var b strings.Builder
	if err := t.Execute(&b, data); err != nil {
		return "", nil, err
	}
	tree, err := parse(b.String())
	if err != nil {
		return "", nil, fmt.Errorf("uiview: %s rendered unreadable %s: %w", v.Name, format, err)
	}
	return b.String(), tree, nil
}

// Frame is one message to a UI: the whole document (Full) or patches.
type Frame struct {
	Version uint64
	Full    bool
	Markup  string
	Patches []uitree.Patch
	Error   string // the view couldn't be rendered now
}

// Watch sends the view in format: the whole document first, then a frame
// of patches each time a render differs from the last one sent. It
// renders again every interval and whenever kick fires (after an input),
// until ctx is cancelled or send fails.
func (v *View) Watch(ctx context.Context, format string, every time.Duration, kick <-chan struct{}, send func(Frame) error) error {
	if _, ok := Formats[format]; !ok {
		return fmt.Errorf("uiview: unknown format %q (xaml, qml, swiftui)", format)
	}
	if every <= 0 {
		every = time.Second
	}
	var (
		last    *uitree.Node
		lastSrc string
		version uint64
		lastErr string
	)
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-kick:
			if !t.Stop() {
				select {
				case <-t.C:
				default:
				}
			}
		case <-t.C:
		}
		t.Reset(every)
		data, err := v.Data(ctx)
		var src string
		var tree *uitree.Node
		if err == nil {
			src, tree, err = v.Render(format, data)
		}
		if err != nil {
			if err.Error() != lastErr {
				lastErr = err.Error()
				version++
				if serr := send(Frame{Version: version, Error: lastErr}); serr != nil {
					return serr
				}
			}
			continue
		}
		lastErr = ""
		if src == lastSrc {
			continue
		}
		version++
		f := Frame{Version: version}
		if patches, full := uitree.Diff(last, tree, src); full {
			f.Full, f.Markup = true, src
		} else {
			f.Patches = patches
		}
		if err := send(f); err != nil {
			return err
		}
		last, lastSrc = tree, src
	}
}

// Registry is the views godeep offers.
type Registry struct{ views map[string]*View }

// Add registers v; a second view with the same name is an error.
func (r *Registry) Add(v *View) error {
	if r.views == nil {
		r.views = map[string]*View{}
	}
	if _, dup := r.views[v.Name]; dup {
		return fmt.Errorf("uiview: %s registered twice", v.Name)
	}
	for f := range v.Templates {
		if _, ok := Formats[f]; !ok {
			return fmt.Errorf("uiview: %s: unknown format %q", v.Name, f)
		}
	}
	r.views[v.Name] = v
	return nil
}

// Get returns the named view.
func (r *Registry) Get(name string) (*View, error) {
	if v, ok := r.views[name]; ok {
		return v, nil
	}
	return nil, errors.New("uiview: no view " + name)
}

// Names lists the views.
func (r *Registry) Names() []string {
	var out []string
	for n := range r.views {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
