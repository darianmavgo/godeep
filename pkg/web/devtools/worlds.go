package devtools

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"hash/crc32"
	"slices"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/value"
)

// Isolated worlds: scripts of a client that the page's own don't see, and the other way
// round. In Chromium such a world has everything of its own but the document. Here it is
// a global object of its own over that of the page (world.js), in the same engine: what a
// script there defines on it, or on window, Window.prototype or Document.prototype, stays
// there. What it changes in other objects, such as Array.prototype, the page sees too.

//go:embed world.js
var worldScript string

// apart is a script that every new document runs in a world of its own.
type apart struct {
	source, world string
	api           bool // with the functions of the console
}

// binding is a function that scripts have to tell the client something.
type binding struct {
	name  string
	world string // only in the worlds of that name; "": in the page's own
}

// all are the worlds of the page shown and its frames: its own first, then theirs.
func (r *scripts) all() []*world {
	if r.w == nil {
		return nil
	}
	return append(r.mains(), r.others...)
}

// at is the world with an id, or nil.
func (r *scripts) at(id int) *world {
	for _, w := range r.all() {
		if w.id == id {
			return w
		}
	}
	return nil
}

// newWorld makes a world for the page shown, in its engine.
func (r *scripts) newWorld(p *content.Page, in *v8.Inspector) *world {
	r.worlds++
	if r.stack != 0 {
		p.Runtime.SetStackSize(r.stack)
	}
	return &world{id: r.worlds, by: r, page: p, in: in, objects: map[int]object{}, groups: map[string][]int{}, next: &r.objects, on: &r.on, bound: map[string]func(string){}}
}

// other finds the isolated world of that name in p, or makes it.
func (r *scripts) other(p *content.Page, name string) (*world, error) {
	main, err := r.of(p)
	if err != nil {
		return nil, err
	}
	for _, w := range r.others {
		if w.name == name && w.page == main.page {
			return w, nil
		}
	}
	w := r.newWorld(main.page, main.in)
	w.name = name
	var failed error
	err = w.do(true, 0, func(ctx context.Context) {
		iso := w.in.Isolate
		var pair value.Value
		names, _ := json.Marshal(iso.Natives())
		if pair, failed = iso.EvalInternal(ctx, strings.TrimSpace(worldScript)+"("+string(names)+")", "devtools-world"); failed != nil {
			return
		}
		if l := pair; l.Kind() == value.KindArray && len(l.Arr().Elements) == 3 {
			w.global, w.own, w.scope = l.Arr().Elements[0], l.Arr().Elements[1].Obj(), l.Arr().Elements[2]
		} else {
			failed = errors.New("Could not create isolated world")
		}
	}, func() {})
	if err = errors.Join(err, failed); err != nil {
		return nil, err
	}
	r.others = append(r.others, w)
	r.announce(w)
	return w, nil
}

// announce tells of a world, and gives it its bindings.
func (r *scripts) announce(w *world) {
	if !r.on || r.quiet {
		return
	}
	frame, origin := r.frameOf(w)
	kind := "default"
	if w.own != nil {
		kind = "isolated"
	}
	e := map[string]any{"id": w.id, "origin": origin, "name": w.name, "uniqueId": r.unique(w)}
	if i := r.s.worker(); i != nil { // which is in no frame
		e["origin"], e["name"] = i.Address()
	} else {
		e["auxData"] = map[string]any{"isDefault": w.own == nil, "type": kind, "frameId": frame}
	}
	r.s.Event("Runtime.executionContextCreated", map[string]any{"context": e})
	for _, b := range r.bindings {
		if b.world == w.name {
			r.bind(w, b.name)
		}
	}
}

// runApart runs a client's script in the world of that name in p.
func (r *scripts) runApart(a apart, p *content.Page) error {
	find := r.other
	if a.world == "" {
		find = func(p *content.Page, _ string) (*world, error) { return r.of(p) }
	}
	w, err := find(p, a.world)
	if err != nil {
		return err
	}
	var failed error
	err = w.do(false, 0, func(ctx context.Context) {
		if a.api {
			defer r.lend(ctx, w)()
		}
		_, _, failed = w.run(ctx, a.source, false)
	}, func() {
		if failed != nil {
			if _, d, err := w.thrown(failed, ""); err == nil && r.on {
				r.s.Event("Runtime.exceptionThrown", map[string]any{"timestamp": ms(time.Now()), "exceptionDetails": d})
			}
		}
	})
	return err
}

// addApart has new documents run a script in a world of its own, and with now the one
// shown too. It returns what ends that.
func (r *scripts) addApart(in apart, now bool) (stop func(), err error) {
	a := &in
	stop = func() { r.aparts = slices.DeleteFunc(r.aparts, func(b *apart) bool { return a == b }) }
	if a.world != "" || a.api {
		r.aparts = append(r.aparts, a)
	} else {
		stop = r.s.target.Watch().First(a.source)
	}
	if now && r.s.page != nil {
		err = r.runApart(*a, r.s.page)
		for _, w := range r.frames {
			err = errors.Join(err, r.runApart(*a, w.page))
		}
	}
	return stop, err
}

// run runs a script in w. later says that v is a promise of the value.
func (w *world) run(ctx context.Context, src string, repl bool) (v value.Value, later bool, err error) {
	if w.own == nil {
		code, err := w.in.CompileAt(src, "", repl)
		if err != nil {
			return v, false, err
		}
		return w.in.RunCode(ctx, code)
	}
	// A script is an expression, whose value is wanted, or else statements.
	code, err := w.in.CompileUntold("(function(__scope) { with (__scope) { return (() => (\n" + src + "\n))(); } })")
	if err != nil {
		if code, err = w.in.CompileUntold("(function(__scope) { with (__scope) { (() => { " + src + "\n})(); } })"); err != nil {
			_, err = w.in.CompileAt(src, "", repl) // for an error that doesn't tell of the function around it
			if err == nil {
				err = errors.New("Gomium can't run this script in an isolated world")
			}
			return v, false, err
		}
	}
	f, _, err := w.in.RunCode(ctx, code)
	if err != nil {
		return v, false, err
	}
	v, err = w.in.Call(ctx, f, value.Undefined(), []value.Value{w.scope})
	return v, false, err
}

// self is what this is for functions that a client calls in w.
func (w *world) self() value.Value {
	if w.own != nil {
		return w.global
	}
	return w.in.Global().Self()
}

// put gives w's scripts a name.
func (w *world) put(name string, v value.Value) {
	if w.own != nil {
		w.own.Set(name, v)
		return
	}
	w.in.Isolate.SetGlobal(name, v)
}

func (r *scripts) isolated(c *Call) (any, error) {
	var in struct {
		Frame string `json:"frameId"`
		Name  string `json:"worldName"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if err := need(c, "frameId"); err != nil {
		return nil, err
	}
	p := r.framed(in.Frame)
	if p == nil {
		return nil, errors.New("No frame for given id found")
	}
	w, err := r.other(p, in.Name)
	if err != nil {
		return nil, err
	}
	return map[string]any{"executionContextId": w.id}, nil
}

// isolateID names the engine of the tab, also while it has no page yet: the frontend
// asks only once.
func (r *scripts) isolateID(*Call) (any, error) {
	return map[string]any{"id": strconv.FormatUint(uint64(crc32.ChecksumIEEE([]byte(r.s.FrameID()))), 16)}, nil
}
