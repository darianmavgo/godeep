package js

import (
	"context"
	"errors"
	"strings"

	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// moduleHost gives the engine the page's module loader (v8.ModuleHost).
type moduleHost struct{ r *Runtime }

func (h moduleHost) ResolveModule(referrer, specifier string) (string, error) {
	if h.r.modNormalize == nil {
		return specifier, nil
	}
	return h.r.modNormalize(referrer, specifier)
}

func (h moduleHost) LoadModule(_ context.Context, url, kind string) (string, error) {
	if h.r.modLoader == nil {
		return "", errors.New("Failed to fetch dynamically imported module: " + url)
	}
	src, err := h.r.modLoader(url, kind)
	if err != nil {
		return "", errors.New("Failed to fetch dynamically imported module: " + url) // the console has the reason
	}
	return src, nil
}

// MakeSheet implements v8.SheetMaker.
func (h moduleHost) MakeSheet(ctx context.Context, text, url string) (value.Value, error) {
	return h.r.internal(ctx, "__cssModule", value.FromString(text), value.FromString(url))
}

func (h moduleHost) InitImportMeta(url string, meta *value.Object) {
	if !strings.Contains(url, ":") {
		url = h.r.DocumentURL
		if h.r.InlineBase != nil {
			url = h.r.InlineBase()
		}
	}
	meta.Set("url", value.FromString(url))
	iso := h.r.v8iso
	meta.Set("resolve", iso.NewFunction("resolve", 1, func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		var name value.Value // undefined is a name like any other
		if len(a) > 0 {
			name = a[0]
		}
		s, err := ignition.ToStr(ctx, iso, name)
		if err != nil {
			return value.Value{}, err
		}
		u, err := h.ResolveModule(url, s)
		if err != nil {
			return value.Value{}, ignition.Throw(iso, "TypeError", "%s", err.Error())
		}
		return value.FromString(u), nil
	}))
}

// evalModule runs a module and all it imports. A module with a top-level
// await may still be running when it returns; its error is reported when it
// comes.
func (r *Runtime) evalModule(ctx context.Context, src, name string, line, col int) error {
	r.modules++ // a module may not write into the document
	file := name
	if !strings.Contains(name, ":") { // it is in an element
		if file = r.DocumentURL; !strings.HasPrefix(name, "inline-") && !strings.HasPrefix(name, "script#") {
			file = "" // which a script made
		}
	}
	p, err := r.v8iso.EvalModuleAt(ctx, src, name, file, line, col)
	r.modules--
	if err != nil {
		return err
	}
	if !r.v8iso.Running() {
		if err := r.v8iso.DrainMicrotasks(ctx); err != nil {
			return err
		}
	}
	state, v := v8.PromiseResult(p)
	switch state {
	case value.PromiseRejected:
		return &ignition.JSException{Val: v}
	case value.PromisePending:
		r.v8iso.OnRejected(p, func(v value.Value) { r.report(&ignition.JSException{Val: v}) })
	}
	return nil
}

// CheckAttribute gives the errors Chromium gives.
func (h moduleHost) CheckAttribute(key, value string) error {
	if key != "type" {
		return errors.New("Invalid attribute key \"" + key + "\".")
	}
	if value != "json" && value != "text" && (value != "css" || h.r.dom == nil) {
		return errors.New("\"" + value + "\" is not a valid module type.")
	}
	return nil
}

// PrepareModule implements v8.Preparer.
func (h moduleHost) PrepareModule(referrer, url, kind string, ready func(context.Context)) bool {
	r := h.r
	if r.PrepareModule == nil {
		return false
	}
	r.Begin()
	r.PrepareModule(referrer, url, kind, func() {
		r.Post(func() {
			defer r.Done()
			ctx, cancel := r.taskCtx()
			defer cancel()
			ready(ctx)
			r.microtasks()
		})
	})
	return true
}
