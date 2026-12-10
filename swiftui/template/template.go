// Package template (godeep/swiftui/template) is html/template for SwiftUI: it
// produces SwiftUI view code a Swift native UI builds (GoDeepKit ViewDoc), safe against
// the data put into it. Its API is html/template's: New, Parse, Execute,
// ExecuteTemplate, Funcs, Lookup, Clone, ParseFiles, ParseGlob, ParseFS,
// Must, a trusted content type (Swift, as HTML) and the escaping helpers
// (SwiftEscapeString, as JSEscapeString).
//
// SwiftUI has no markup to load at run time, so the output is a strict
// subset of SwiftUI's own syntax (views with arguments, trailing
// children in braces, modifiers), which the app's interpreter
// (mac-app GoDeepKit/ViewDoc.swift, ios-app) turns into real views:
//
//	VStack(alignment: .leading, spacing: 8) {
//	    Text({{.Title}}).font(.title).id("title")
//	    Button("Start").id("start")
//	}.id("root")
//
// No closures: a Button, Toggle or TextField with an id sends what the
// person did back to godeep by that id, and godeep decides what it means.
//
// Every {{action}} is escaped for where it lands: in code it becomes a
// Swift literal (a quoted string, a number, true/false), so data is
// always a value; inside a string literal it is escaped as string content
// (a backslash can't start an interpolation). An action in a comment or a
// multi-line string is an error at the first Execute.
//
// ParseDoc reads the result back as a component tree (pkg/uitree), so
// the next render goes to the app as patches to components found by
// their .id.
package template

import (
	"io"
	"io/fs"
	"text/template"
	"text/template/parse"

	"godeep/internal/ctxtmpl"
)

// Template is a specialized text/template that produces safe SwiftUI code.
type Template struct {
	text *template.Template
	set  *ctxtmpl.Set // shared by every template associated with this one
}

// FuncMap is the type of the map defining the mapping from names to
// functions, as in html/template.
type FuncMap map[string]any

func newSet() *ctxtmpl.Set { return &ctxtmpl.Set{Lang: lang, Esc: escapers} }

// New allocates a new SwiftUI template with the given name.
func New(name string) *Template {
	s := newSet()
	return &Template{text: s.NewText(name), set: s}
}

// Must panics if err is non-nil, as template.Must.
func Must(t *Template, err error) *Template {
	if err != nil {
		panic(err)
	}
	return t
}

func (t *Template) wrap(tt *template.Template) *Template {
	if tt == nil {
		return nil
	}
	return &Template{text: tt, set: t.set}
}

// Name returns the name of the template.
func (t *Template) Name() string { return t.text.Name() }

// New allocates a new template associated with t, with the same delimiters.
func (t *Template) New(name string) *Template { return t.wrap(t.text.New(name)) }

// Parse parses text as a template body for t.
func (t *Template) Parse(text string) (*Template, error) {
	if err := t.set.CheckMutable("Parse"); err != nil {
		return nil, err
	}
	if _, err := t.text.Parse(text); err != nil {
		return nil, err
	}
	return t, nil
}

// AddParseTree associates tree with t under name.
func (t *Template) AddParseTree(name string, tree *parse.Tree) (*Template, error) {
	if err := t.set.CheckMutable("AddParseTree"); err != nil {
		return nil, err
	}
	nt, err := t.text.AddParseTree(name, tree)
	if err != nil {
		return nil, err
	}
	return t.wrap(nt), nil
}

// Execute applies the template to data and writes the SwiftUI code to w. The
// first Execute escapes the whole set; it can't be changed after that.
func (t *Template) Execute(w io.Writer, data any) error {
	return t.set.Execute(t.text, w, "", data)
}

// ExecuteTemplate applies the template associated with t named name.
func (t *Template) ExecuteTemplate(w io.Writer, name string, data any) error {
	return t.set.Execute(t.text, w, name, data)
}

// Funcs adds funcs to t's function map.
func (t *Template) Funcs(funcMap FuncMap) *Template {
	t.text.Funcs(template.FuncMap(funcMap))
	return t
}

// Delims sets the action delimiters.
func (t *Template) Delims(left, right string) *Template {
	t.text.Delims(left, right)
	return t
}

// Option sets options, as text/template's Option.
func (t *Template) Option(opt ...string) *Template {
	t.text.Option(opt...)
	return t
}

// Lookup returns the template with the given name associated with t.
func (t *Template) Lookup(name string) *Template { return t.wrap(t.text.Lookup(name)) }

// Templates returns the templates associated with t, including t.
func (t *Template) Templates() []*Template {
	var out []*Template
	for _, tt := range t.text.Templates() {
		out = append(out, t.wrap(tt))
	}
	return out
}

// DefinedTemplates lists the defined templates, as text/template's.
func (t *Template) DefinedTemplates() string { return t.text.DefinedTemplates() }

// Clone returns a duplicate of t and its associated templates, which can
// be changed and executed independently. It fails once t was executed.
func (t *Template) Clone() (*Template, error) {
	if err := t.set.CheckMutable("Clone"); err != nil {
		return nil, err
	}
	c, err := t.text.Clone()
	if err != nil {
		return nil, err
	}
	return &Template{text: c, set: newSet()}, nil
}

// ParseFiles creates a template from the named files (named after the
// first file's base name).
func ParseFiles(filenames ...string) (*Template, error) {
	return parseFiles(nil, nil, filenames, false)
}

// ParseFiles parses the named files and associates them with t.
func (t *Template) ParseFiles(filenames ...string) (*Template, error) {
	return parseFiles(t, nil, filenames, false)
}

// ParseGlob creates a template from the files pattern matches.
func ParseGlob(pattern string) (*Template, error) {
	return parseFiles(nil, nil, []string{pattern}, true)
}

// ParseGlob parses the files pattern matches and associates them with t.
func (t *Template) ParseGlob(pattern string) (*Template, error) {
	return parseFiles(t, nil, []string{pattern}, true)
}

// ParseFS is ParseGlob on fsys, with several patterns.
func ParseFS(fsys fs.FS, patterns ...string) (*Template, error) {
	return parseFiles(nil, fsys, patterns, true)
}

// ParseFS parses fsys's files matching patterns and associates them with t.
func (t *Template) ParseFS(fsys fs.FS, patterns ...string) (*Template, error) {
	return parseFiles(t, fsys, patterns, true)
}

func parseFiles(t *Template, fsys fs.FS, patterns []string, glob bool) (*Template, error) {
	names, texts, err := ctxtmpl.ReadFiles(fsys, patterns, glob)
	if err != nil {
		return nil, err
	}
	for i, name := range names {
		var tmpl *Template
		switch {
		case t == nil:
			t = New(name)
			tmpl = t
		case name == t.Name():
			tmpl = t
		default:
			tmpl = t.New(name)
		}
		if _, err := tmpl.Parse(texts[i]); err != nil {
			return nil, err
		}
	}
	return t, nil
}
