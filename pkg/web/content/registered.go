package content

import (
	"maps"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// RegisterProperty is CSS.registerProperty.
func (p *Page) RegisterProperty(name, syntax string, inherits bool, initial *string) *css.PropertyError {
	if !strings.HasPrefix(name, "--") || len(name) < 3 {
		return &css.PropertyError{Name: "SyntaxError", Message: "Custom property names must start with '--'."}
	}
	if _, ok := p.registered[name]; ok {
		return &css.PropertyError{Name: "InvalidModificationError", Message: "The name provided has already been registered."}
	}
	prop, err := css.NewProperty(syntax, inherits, initial)
	if err != nil {
		return err
	}
	if initial != nil && strings.Contains(prop.Initial, "url(") {
		prop.Initial = p.wholeURLs(prop.Initial)
	}
	all := maps.Clone(p.registered)
	if all == nil {
		all = map[string]css.Property{}
	}
	all[name] = prop
	p.registered = all
	if p.styler != nil {
		p.styler.Register(all)
	}
	p.stylesDirty, p.boxDirty, p.frameDirty = true, true, true
	return nil
}

// RegisteredValue is the type that the computed value of a registered custom
// property of n has, and the values in it. It is nil if there is none.
func (p *Page) RegisteredValue(n *dom.Node, name string) []string {
	if p.ComputedStyle(n, name) == "" {
		return nil
	}
	st := p.Styles[n]
	if st == nil {
		return nil
	}
	return st.Typed(name)
}
