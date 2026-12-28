package v8

import (
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// realmState is what each realm has of its own: a global object and a set of
// built-ins. The Isolate points to that of the function that runs, and all else
// in it belongs to the realms together. A built-in thus needs to know nothing
// of realms: it finds the objects of the realm it was made in.
type realmState struct {
	in *value.Intrinsics
	id int // index in Isolate.realms

	global  *value.Object
	natives int // see EndNatives
	cells   map[string]*value.Cell

	objProto, funcProto, arrProto, strProto, numProto *value.Object
	boolProto, bigIntProto, symProto                  *value.Object
	errProto, mapProto, setProto                      *value.Object
	weakMapProto, weakSetProto                        *value.Object
	regExpProto, promiseProto, dateProto              *value.Object
	abProto, sabProto, dvProto, taProto               *value.Object
	errProtos                                         map[string]*value.Object
	taProtos                                          map[string]*value.Object
	protos                                            map[string]*value.Object // of other built-ins
	intr                                              map[string]V             // intrinsic functions used by other built-ins

	evalFn, hasInstance, promiseCtor *value.Function
	arrayValues, arrayIterNext       *value.Function
	guards                           guards
	getterOf                         map[string][2]*value.Function // see ShowGetter

	// defineError makes a global class of errors.
	defineError func(name string, n int, proto *value.Object, init func(ctx Ctx, o *value.Object, a []V) error)
	wasmProtos  map[string]*value.Object

	temporal        *temporalClasses
	intlLegacy      *value.Symbol
	installChunking func()
	hosted          *value.Env
}

func newRealmState(in *value.Intrinsics) *realmState {
	r := &realmState{
		in: in, cells: map[string]*value.Cell{},
		errProtos: map[string]*value.Object{}, taProtos: map[string]*value.Object{},
		protos: map[string]*value.Object{}, intr: map[string]V{}, wasmProtos: map[string]*value.Object{},
	}
	in.State = r
	return r
}

func (iso *Isolate) useState(r *realmState) {
	iso.realmState, iso.shapes.Intrinsics = r, r.in
}

func (iso *Isolate) realm() *value.Intrinsics { return iso.shapes.Realm() }

// EnterRealm makes r the realm that runs, and returns the one that did.
func (iso *Isolate) EnterRealm(r *value.Intrinsics) *value.Intrinsics {
	old := iso.realm()
	if r != old {
		if r == nil {
			r = iso.shapes.Main
		}
		iso.useState(r.State.(*realmState))
	}
	return old
}

// adopt makes the functions of ba ones of the realm that runs.
func (iso *Isolate) adopt(ba *ignition.BytecodeArray) {
	if src := ba.Src(); src != nil {
		src.Realm = iso.realm()
		if src.ID == 0 {
			iso.numbered(src)
			if iso.dbg != nil {
				iso.dbg.compiled(src)
			}
			if iso.Adopted != nil && !src.Internal {
				iso.Adopted(src)
			}
		}
		if iso.cfg.cover != nil {
			iso.cfg.cover.began(ba)
		}
	}
}
