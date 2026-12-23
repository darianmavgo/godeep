package v8

import (
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// jsRealm is one d8 Realm: a global object and the security token that
// decides whether another realm may touch it.
type jsRealm struct {
	global   *value.Object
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
	iso.realms = []jsRealm{{global: iso.global, token: 0}}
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
	g := iso.newObj(iso.global.Proto)
	g.MakeDict()
	token := iso.realms[iso.curRealm].token
	if !sameToken {
		iso.nextToken++
		token = iso.nextToken
	}
	id := len(iso.realms)
	iso.markRealm(g, id)
	iso.realms = append(iso.realms, jsRealm{global: g, token: token})
	return id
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
	iso.global.Define("Realm", o.Self(), value.HiddenFlags)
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
	g := iso.newObj(iso.global.Proto)
	g.MakeDict()
	token := old.token
	if !sameOrigin {
		iso.nextToken++
		token = iso.nextToken
	}
	iso.markRealm(g, i)
	iso.realms[i] = jsRealm{global: g, token: token}
	return nil
}
