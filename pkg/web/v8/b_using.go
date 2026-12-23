package v8

import (
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// disposer is what the using declarations of one scope have added.
type disposer struct {
	list         []disposable
	failed       error
	need, waited bool
}

// NewDisposer implements ignition.Host.
func (iso *Isolate) NewDisposer() V {
	o := iso.newObj(nil)
	o.Data = &disposer{}
	return value.FromObject(o)
}

// AddDisposable implements ignition.Host.
func (iso *Isolate) AddDisposable(ctx Ctx, d, v V, async bool) error {
	s := d.Obj().Data.(*disposer)
	if v.IsNullish() {
		if async {
			s.list = append(s.list, disposable{async: true})
		}
		return nil
	}
	if !v.IsObject() {
		return iso.typeError("%s is not an object", ignition.Describe(v))
	}
	m, err := iso.disposeMethod(ctx, v, async)
	if err == nil {
		s.list = append(s.list, disposable{v, m, async})
	}
	return err
}

// DisposeFailed implements ignition.Host.
func (iso *Isolate) DisposeFailed(ctx Ctx, d, err V) {
	s := d.Obj().Data.(*disposer)
	s.failed = iso.suppress(ctx, s.failed, &ignition.JSException{Val: err})
}

// DisposeStep implements ignition.Host.
func (iso *Isolate) DisposeStep(ctx Ctx, d V) (V, bool, error) {
	s := d.Obj().Data.(*disposer)
	for len(s.list) > 0 {
		x := s.list[len(s.list)-1]
		if !x.async && s.need && !s.waited {
			s.need = false
			return V{}, false, nil
		}
		s.list = s.list[:len(s.list)-1]
		if x.method.Kind() == kindUndef {
			s.need = true
			continue
		}
		r, err := iso.Call(ctx, x.method, x.v, nil)
		if err != nil {
			s.failed = iso.suppress(ctx, s.failed, err)
		} else if x.async {
			s.waited = true
			return r, false, nil
		}
	}
	if s.need && !s.waited {
		s.need = false
		return V{}, false, nil
	}
	return V{}, true, s.failed
}
