package content

import (
	"maps"
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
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

// RegisteredProperty is what the custom property name is registered as, and whether a
// script did that. It reports false if it isn't.
func (p *Page) RegisteredProperty(name string) (prop css.Property, made, ok bool) {
	if prop, ok = p.registered[name]; ok {
		return prop, true, true
	}
	if p.styler != nil {
		prop, ok = p.styler.Registered(name)
	}
	return prop, false, ok
}

// FitsRegistered reports whether value is one for the registered custom property name of
// n, or of its pseudo-element part, with the variables that it uses in it. n can be nil.
// It is right if it says as much without them.
func (p *Page) FitsRegistered(n *dom.Node, part, name, value string) (right, fits bool) {
	prop, _, ok := p.RegisteredProperty(name)
	if !ok || slices.Contains(cssWide, strings.ToLower(value)) || prop.Fits(value) {
		return true, true
	}
	if n == nil {
		return false, false
	}
	p.settleStyles(n)
	st := p.Styles[n]
	if st != nil && part != "" {
		st = p.styler.PartStyle(n, part)
	}
	return false, st != nil && prop.Fits(css.WithVars(value, st))
}

var cssWide = []string{"initial", "inherit", "unset", "revert", "revert-layer", "revert-rule"}

// MadeProperties are the names of the custom properties that scripts have registered.
func (p *Page) MadeProperties() []string { return slices.Sorted(maps.Keys(p.registered)) }
