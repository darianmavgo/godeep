package js

import (
	_ "embed"
	"strconv"
	"strings"
	"sync"

	"godeep/pkg/web/v8/value"
)

//go:embed consts.txt
var constsText string

type numberOf struct {
	name string
	n    value.Value
}

type classNumbers struct {
	class             string
	consts            []numberOf
	lengths, ofStatic []numberOf // by function
}

var classConsts = sync.OnceValue(func() (l []classNumbers) {
	for s := range strings.Lines(constsText) {
		w := strings.Fields(s)
		if len(w) == 0 || w[0] == "#" {
			continue
		}
		c := classNumbers{class: w[0]}
		for _, f := range w[1:] {
			name, num, _ := strings.Cut(f, "=")
			x, _ := strconv.ParseFloat(num, 64)
			n := value.FromNumber(x)
			if fn, ok := strings.CutPrefix(name, ".static/"); ok {
				c.ofStatic = append(c.ofStatic, numberOf{fn, n})
			} else if fn, ok := strings.CutPrefix(name, "."); ok {
				c.lengths = append(c.lengths, numberOf{fn, n})
			} else {
				c.consts = append(c.consts, numberOf{name, n})
			}
		}
		l = append(l, c)
	}
	return l
})

// constants gives the interfaces their fixed numbers, and their functions the
// lengths that consts.txt has for them.
func (r *Runtime) constants() {
	g := r.v8iso.Global()
	for _, c := range classConsts() {
		v, _ := g.Peek(c.class)
		if v.Kind() != value.KindFunction {
			continue
		}
		class := r.v8iso.Own(v.Fn())
		p, _ := class.Peek("prototype")
		if p.Kind() != value.KindObject {
			continue
		}
		for _, n := range c.consts {
			class.Define(n.name, n.n, value.Enumerable)
			p.Obj().Define(n.name, n.n, value.Enumerable)
		}
		set := func(o *value.Object, l []numberOf) {
			for _, n := range l {
				if f, _ := o.Peek(n.name); f.Kind() == value.KindFunction {
					r.v8iso.Own(f.Fn()).Define("length", n.n, value.Configurable)
				}
			}
		}
		set(p.Obj(), c.lengths)
		set(class, c.ofStatic)
	}
}
