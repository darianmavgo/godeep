package v8

import (
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// jsRealm is one d8 Realm: a global object and the security token that
// decides whether another realm may touch it.
type jsRealm struct {
	global   *value.Object
	cells    map[string]*value.Cell
	token    int
	detached bool
}

// realmMark is kept off value.Object so ordinary objects stay 112 bytes.
type realmMark struct {
	id       int
	detached bool
}

func (iso *Isolate) markRealm(g *value.Object, id int) {
	if iso.realmOf == nil {
		iso.realmOf = map[*value.Object]realmMark{}
	}
	iso.realmOf[g] = realmMark{id: id}
}

func (iso *Isolate) ensureRealms() {
	if len(iso.realms) > 0 {
		return
	}
	iso.markRealm(iso.global, 0)
	iso.realms = []jsRealm{{global: iso.global, cells: iso.cells, token: 0}}
}

// CheckRealmAccess fails when v is a realm global the current realm may not
// touch.
func (iso *Isolate) CheckRealmAccess(v V) error {
	if !v.IsObject() {
		return nil
	}
	o := v.Object(iso.shapes)
	if o == nil {
		return nil
	}
	iso.ensureRealms()
	mark, ok := iso.realmOf[o]
	if !ok {
		return nil
	}
	if mark.id < 0 || mark.id >= len(iso.realms) {
		return nil
	}
	r := iso.realms[mark.id]
	if mark.detached || r.detached || iso.curRealm < 0 || iso.curRealm >= len(iso.realms) || r.token != iso.realms[iso.curRealm].token {
		return ignition.Throw(iso, "TypeError", "no access")
	}
	return nil
}

func (iso *Isolate) newRealm(sameToken bool) int {
	iso.ensureRealms()
	g := iso.newRealmGlobal()
	token := iso.realms[iso.curRealm].token
	if !sameToken {
		iso.nextToken++
		token = iso.nextToken
	}
	id := len(iso.realms)
	iso.markRealm(g, id)
	iso.realms = append(iso.realms, jsRealm{global: g, cells: map[string]*value.Cell{}, token: token})
	return id
}

func (iso *Isolate) newRealmGlobal() *value.Object {
	src := iso.realms[0].global
	g := iso.newObj(src.Proto)
	g.MakeDict()
	for _, k := range src.Keys() {
		if k == "globalThis" {
			continue
		}
		if v, ok := src.Get(k); ok {
			g.Define(k, v, value.HiddenFlags)
		}
	}
	g.Define("globalThis", g.Self(), value.HiddenFlags)
	return g
}

func (iso *Isolate) realmIndex(v V) (int, error) {
	iso.ensureRealms()
	n := 0
	switch v.Kind() {
	case value.KindSmi:
		n = int(v.Int())
	case value.KindNumber:
		n = int(v.Num())
	case value.KindUndefined:
	default:
		return 0, ignition.Throw(iso, "Error", "Invalid realm index")
	}
	if n < 0 || n >= len(iso.realms) || iso.realms[n].global == nil {
		return 0, ignition.Throw(iso, "Error", "Invalid realm index")
	}
	return n, nil
}

// InstallD8Realm adds d8's Realm object to the global object.
func (iso *Isolate) InstallD8Realm() {
	iso.ensureRealms()
	o := iso.newObj(iso.objProto)
	iso.method(o, "current", 0, func(Ctx, V, []V) (V, error) {
		iso.ensureRealms()
		return value.Smi(int32(iso.curRealm)), nil
	})
	iso.method(o, "create", 0, func(Ctx, V, []V) (V, error) {
		return value.Smi(int32(iso.newRealm(false))), nil
	})
	iso.method(o, "createAllowCrossRealmAccess", 0, func(Ctx, V, []V) (V, error) {
		return value.Smi(int32(iso.newRealm(true))), nil
	})
	iso.method(o, "global", 1, func(_ Ctx, _ V, a []V) (V, error) {
		i, err := iso.realmIndex(arg(a, 0))
		if err != nil {
			return V{}, err
		}
		return iso.realms[i].global.Self(), nil
	})
	iso.method(o, "detachGlobal", 1, func(_ Ctx, _ V, a []V) (V, error) {
		i, err := iso.realmIndex(arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if i == 0 || i == iso.curRealm {
			return V{}, ignition.Throw(iso, "Error", "Invalid realm index")
		}
		iso.realms[i].detached = true
		iso.realmOf[iso.realms[i].global] = realmMark{id: i, detached: true}
		return value.Undefined(), nil
	})
	iso.method(o, "dispose", 1, func(_ Ctx, _ V, a []V) (V, error) {
		i, err := iso.realmIndex(arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if i == 0 || i == iso.curRealm {
			return V{}, ignition.Throw(iso, "Error", "Invalid realm index")
		}
		iso.realms[i].detached = true
		iso.realmOf[iso.realms[i].global] = realmMark{id: i, detached: true}
		iso.realms[i].global = nil
		return value.Undefined(), nil
	})
	iso.method(o, "navigate", 1, func(_ Ctx, _ V, a []V) (V, error) {
		return value.Undefined(), iso.navigateRealm(arg(a, 0), false)
	})
	iso.method(o, "navigateSameOrigin", 1, func(_ Ctx, _ V, a []V) (V, error) {
		return value.Undefined(), iso.navigateRealm(arg(a, 0), true)
	})
	iso.method(o, "eval", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		i, err := iso.realmIndex(arg(a, 0))
		if err != nil {
			return V{}, err
		}
		src, err := ignition.ToStr(ctx, iso, arg(a, 1))
		if err != nil {
			return V{}, err
		}
		if len(a) > 2 && a[2].IsObject() {
			if _, err := ignition.GetV(ctx, iso, a[2], "type"); err != nil {
				return V{}, err
			}
		}
		i, err = iso.realmIndex(arg(a, 0))
		if err != nil {
			return V{}, err
		}
		return iso.evalInRealm(ctx, i, src)
	})
	iso.method(o, "owner", 1, func(_ Ctx, _ V, a []V) (V, error) {
		iso.ensureRealms()
		v := arg(a, 0)
		if !v.IsObject() {
			return V{}, ignition.Throw(iso, "Error", "Invalid argument")
		}
		if o := v.Object(iso.shapes); o != nil {
			if mark, ok := iso.realmOf[o]; ok {
				if mark.detached {
					return value.Undefined(), nil
				}
				return value.Smi(int32(mark.id)), nil
			}
		}
		return value.Smi(int32(iso.curRealm)), nil
	})
	iso.global.Define("Realm", o.Self(), value.HiddenFlags)
}

func (iso *Isolate) evalInRealm(ctx Ctx, i int, src string) (V, error) {
	r := iso.realms[i]
	if r.detached || r.global == nil {
		return V{}, ignition.Throw(iso, "Error", "Invalid realm index")
	}
	if r.cells == nil {
		r.cells = map[string]*value.Cell{}
		iso.realms[i].cells = r.cells
	}
	oldG, oldC, oldR := iso.global, iso.cells, iso.curRealm
	iso.global, iso.cells, iso.curRealm = r.global, r.cells, i
	defer func() { iso.global, iso.cells, iso.curRealm = oldG, oldC, oldR }()
	return iso.Eval(ctx, src)
}

func (iso *Isolate) navigateRealm(v V, sameOrigin bool) error {
	i, err := iso.realmIndex(v)
	if err != nil {
		return err
	}
	if i == 0 || i == iso.curRealm {
		return ignition.Throw(iso, "Error", "Invalid realm index")
	}
	old := iso.realms[i]
	iso.realmOf[old.global] = realmMark{id: i, detached: true}
	g := iso.newRealmGlobal()
	token := old.token
	if !sameOrigin {
		iso.nextToken++
		token = iso.nextToken
	}
	iso.markRealm(g, i)
	iso.realms[i] = jsRealm{global: g, cells: map[string]*value.Cell{}, token: token}
	return nil
}
