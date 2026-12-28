package v8

import (
	"context"
	"slices"
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// checks is V8's mode for what a tool evaluates to show it while something is typed
// (DebugInfo::kSideEffects): functions run, but the first that may change something is
// refused. What the evaluation itself has made may be changed.
type checks struct {
	in    *Inspector
	code  map[*ignition.BytecodeArray]*ignition.BytecodeArray // with stops; nil: may have a side effect
	fresh map[any]bool                                        // the objects that were made
	made  struct {
		c  *ignition.CallInfo // that is about to make one
		pc int
	}
	bound  map[*value.Function]bool // functions that getters of Intl made
	host   bool                     // a function of the host runs, which has none
	failed bool
}

// Purely runs fn, and ends it with V8's EvalError at the first possible side effect.
func (in *Inspector) Purely(fn func() (V, error)) (V, error) {
	k := &checks{in: in, code: map[*ignition.BytecodeArray]*ignition.BytecodeArray{}, fresh: map[any]bool{}, bound: map[*value.Function]bool{}}
	was, re, jobs := in.checks, in.re, len(in.microtasks)
	in.checks = k
	v, err := func() (V, error) {
		defer func() {
			in.checks, in.re = was, re
			in.microtasks = in.microtasks[:min(jobs, len(in.microtasks))]
		}()
		return fn()
	}()
	if k.failed {
		return V{}, in.Changes()
	}
	return v, err
}

// nowhere is the place of an error that no script has thrown.
var nowhere = &ignition.Place{}

// runTyped runs a script that somebody has typed.
func (iso *Isolate) runTyped(ctx Ctx, fn *value.Function, this V) (V, error) {
	if iso.checks != nil {
		return iso.checks.run(ctx, fn, this, nil, V{})
	}
	return ignition.Run(ctx, iso, fn, this, nil)
}

// Fulfilled is what the promise v has been fulfilled with: nothing waits for one where
// nothing may have a side effect.
func (in *Inspector) Fulfilled(v V) (V, error) {
	if v.Kind() == value.KindObject {
		if p := v.Obj().PromiseData(); p != nil && p.State == value.PromiseFulfilled {
			return p.Result, nil
		}
	}
	return V{}, in.Changes()
}

// Changes is V8's error of a function that may have a side effect.
func (in *Inspector) Changes() error {
	err := ignition.Throw(in.Isolate, "EvalError", "Possible side-effect in debug-evaluate")
	if e, ok := err.(*ignition.JSException); ok {
		e.At = nowhere
	}
	return err
}

// asHost runs fn as if a function of the host did.
func (iso *Isolate) asHost(fn func()) {
	if k := iso.checks; k != nil && !k.host {
		k.host = true
		defer func() { k.host = false }()
	}
	fn()
}

// Unchecked runs fn, which has no side effect that counts, such as to compile an attribute
// that is a listener.
func (iso *Isolate) Unchecked(fn func()) {
	was := iso.checks
	iso.checks = nil
	defer func() { iso.checks = was }()
	fn()
}

// CallReader is Call for a function of the host that a property is read with, such as
// that of an element by its name: it has no side effect.
func (iso *Isolate) CallReader(ctx context.Context, f, this V, args []V) (v V, err error) {
	if iso.checks == nil {
		return iso.Call(ctx, f, this, args)
	}
	iso.asHost(func() { v, err = iso.Call(ctx, f, this, args) })
	return v, err
}

// SideEffect is for a function of the host that has one: an error if there must be none.
func (iso *Isolate) SideEffect() error {
	if iso.checks != nil {
		return iso.checks.refuse()
	}
	return nil
}

func (k *checks) refuse() error {
	k.failed = true
	return ignition.Refused
}

func thing(v V) any {
	switch v.Kind() {
	case value.KindObject:
		return v.Obj()
	case value.KindArray:
		return v.Arr()
	case value.KindFunction:
		return v.Fn()
	}
	return nil
}

func (k *checks) makes(v V) {
	if x := thing(v); x != nil && !k.host {
		k.fresh[x] = true
	}
}

// may says whether v can be changed (PerformSideEffectCheckForObject).
func (k *checks) may(v V) bool { return !v.IsObject() || k.fresh[thing(v)] }

// run is runJS.
func (k *checks) run(ctx Ctx, fn *value.Function, this V, args []V, target V) (V, error) {
	ba := ignition.Prepare(fn)
	inside := k.host
	defer func() { k.host = inside }()
	if ba.Internal() {
		if !inside && (target.Kind() != value.KindUndefined || !k.pureHost(fn, this)) { // the constructors of the host all count
			return V{}, k.refuse()
		}
		k.host = true
		return ignition.RunAs(ctx, k.in.Isolate, fn, ba, this, args, target)
	}
	k.host = false
	c, ok := k.code[ba]
	if !ok {
		c = checked(ba)
		k.code[ba] = c
	}
	if c == nil {
		return V{}, k.refuse()
	}
	v, err := ignition.RunAs(ctx, k.in.Isolate, fn, c, this, args, target)
	if err == nil && ba.IsAsync && !ba.IsGenerator && v.Kind() == value.KindObject {
		if p := v.Obj().PromiseData(); p != nil && p.State == value.PromiseRejected {
			return V{}, k.refuse()
		}
	}
	return v, err
}

// checked is ba with stops where something is made or changed, or nil if it has an
// instruction that is a side effect (DebugEvaluate::FunctionGetSideEffectState).
func checked(ba *ignition.BytecodeArray) *ignition.BytecodeArray {
	code := slices.Clone(ba.Code)
	stop := func(pc int) {
		if pc < len(code) {
			code[pc].Op = ignition.OpDebugBreak
		}
	}
	for pc := range ba.Code {
		switch in := &ba.Code[pc]; {
		case changes(in):
			return nil
		case makes(in.Op):
			stop(pc)
			stop(pc + 1)
		case changesObject(in.Op), in.Op == ignition.OpGetIterator, in.Op == ignition.OpArraySpread:
			stop(pc)
		}
	}
	b, c := *ba, *ba.Compiled
	b.Compiled = &c
	b.Fast, b.Sparkplug = code, nil
	return &b
}

func changes(in *ignition.Instruction) bool {
	switch in.Op {
	case ignition.OpStaGlobal, ignition.OpInitGlobal, ignition.OpDeclareVars, ignition.OpDeclareFunc, ignition.OpStaLookup, ignition.OpDeleteLookup,
		ignition.OpDeleteNamedProperty, ignition.OpDeleteKeyedProperty, ignition.OpSetSuper, ignition.OpNewPrivateName, ignition.OpCopyDataProps,
		ignition.OpCopyDataPropsExcept, ignition.OpTemplateObject, ignition.OpCallEval, ignition.OpImport, ignition.OpImportMeta, ignition.OpStaAnnexB,
		ignition.OpNewDisposer, ignition.OpAddDisposable, ignition.OpDispose, ignition.OpDisposeStep, ignition.OpInitialYield, ignition.OpYield,
		ignition.OpAwait, ignition.OpDelegateCall, ignition.OpDebugger:
		return true
	case ignition.OpStaContext:
		return in.A > 0
	case ignition.OpCreateArgs:
		return in.A == 1
	}
	return false
}

func makes(op ignition.Opcode) bool {
	switch op {
	case ignition.OpCreateObject, ignition.OpCreateArray, ignition.OpCloneArray, ignition.OpCreateRegExp, ignition.OpCreateClosure,
		ignition.OpCreateArgs, ignition.OpCreateRest, ignition.OpCreateClass, ignition.OpIterRest:
		return true
	}
	return false
}

func changesObject(op ignition.Opcode) bool {
	switch op {
	case ignition.OpSetNamedProperty, ignition.OpSetKeyedProperty, ignition.OpSetPrivate, ignition.OpStaContext:
		return true
	}
	return false
}

// stopped is asked before an instruction that checked has replaced.
func (k *checks) stopped(c *ignition.CallInfo) error {
	regs, env, ok := c.Frame()
	ba := codeOf(c)
	if !ok || ba == nil {
		return nil
	}
	if k.made.c == c && k.made.pc == c.PC-1 {
		if was := &ba.Code[c.PC-1]; was.Op == ignition.OpCreateClass {
			k.makes(regs[was.C])
			k.makes(regs[was.C+1])
		} else {
			k.makes(c.Result())
		}
	}
	k.made.c = nil
	switch in := &ba.Code[c.PC]; {
	case makes(in.Op):
		k.made.c, k.made.pc = c, c.PC
	case in.Op == ignition.OpStaContext:
		if env == c.Fn.ClosureEnv {
			return k.refuse()
		}
	case in.Op == ignition.OpGetIterator, in.Op == ignition.OpArraySpread:
		if v := c.Result(); v.Kind() == value.KindObject && isIterator(v.Obj()) && !k.may(v) {
			return k.refuse()
		}
	case changesObject(in.Op):
		if !k.may(regs[in.A]) {
			return k.refuse()
		}
	}
	return nil
}

// native is asked before a function that isn't written in JavaScript runs
// (Debug::PerformSideEffectCheck).
func (k *checks) native(fn *value.Function, this V) error {
	if k.host || pureBuiltins[fn.Name] || k.bound[fn] {
		return nil
	}
	if get, ok := strings.CutPrefix(fn.Name, "get "); ok && !impureGetters[get] {
		if regExpFlags[get] && !k.may(this) {
			return k.refuse()
		}
		return nil
	}
	if ownBuiltins[fn.Name] {
		if k.may(this) {
			return nil
		}
		if o := this.Obj(); fn.Name == "add" && this.Kind() == value.KindObject && o.Data != nil && !isCollection(o) {
			return nil // one of Temporal's, which makes another
		}
	}
	return k.refuse()
}

// returned notes that fn has made v.
func (k *checks) returned(fn *value.Function, v V, args []V, constructs bool) {
	switch {
	case !v.IsObject() || k.host:
	case v.Kind() == value.KindFunction && (fn.Name == "get compare" || fn.Name == "get format"):
		k.bound[v.Fn()] = true
	case constructs && fn.Name != "Object", makers[fn.Name]:
		if !slices.ContainsFunc(args, func(a V) bool { return a.IsObject() && thing(a) == thing(v) }) {
			k.makes(v)
		}
	case fn.Name == "Object" && !arg(args, 0).IsObject():
		k.makes(v)
	}
}

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// The functions of V8's list that have no side effect (BuiltinGetSideEffectState).
var pureBuiltins = wordSet(`getClientRect Object create entries getOwnPropertyDescriptor getOwnPropertyDescriptors getOwnPropertyNames getOwnPropertySymbols
getPrototypeOf groupBy hasOwn is isExtensible isFrozen isSealed keys valueOf values hasOwnProperty isPrototypeOf propertyIsEnumerable toString
toLocaleString isArray Array from indexOf of includes at concat find findIndex findLast findLastIndex flat flatMap join lastIndexOf slice toReversed
toSorted toSpliced with forEach every some filter map reduce reduceRight
Int8Array Uint8Array Uint8ClampedArray Int16Array Uint16Array Int32Array Uint32Array Float16Array Float32Array Float64Array BigInt64Array BigUint64Array
subarray ArrayBuffer isView DataView getInt8 getUint8 getInt16 getUint16 getInt32 getUint32 getFloat16 getFloat32 getFloat64 getBigInt64 getBigUint64
Boolean Date now parse getDate getDay getFullYear getHours getMilliseconds getMinutes getMonth getSeconds getTime getTimezoneOffset getUTCDate getUTCDay
getUTCFullYear getUTCHours getUTCMilliseconds getUTCMinutes getUTCMonth getUTCSeconds getYear toDateString toISOString toUTCString toLocaleDateString
toLocaleTimeString toTimeString toJSON [Symbol.toPrimitive] DisposableStack AsyncDisposableStack Map get has WeakMap
abs acos acosh asin asinh atan atanh atan2 ceil cbrt expm1 clz32 cos cosh exp floor f16round fround hypot imul log log1p log2 log10 max min pow round sign
sin sinh sumPrecise sqrt tan tanh trunc Number isFinite isInteger isNaN isSafeInteger parseFloat parseInt toExponential toFixed toPrecision
BigInt asIntN asUintN Set WeakSet fromCharCode fromCodePoint String anchor big blink bold charAt charCodeAt codePointAt endsWith fixed fontcolor
fontsize isWellFormed italics link match matchAll padEnd padStart repeat replace replaceAll search small split startsWith strike sub substr substring sup
toLocaleLowerCase toLocaleUpperCase toLowerCase toUpperCase localeCompare normalize toWellFormed trim trimEnd trimStart Symbol keyFor stringify
decodeURI decodeURIComponent encodeURI encodeURIComponent escape unescape bind call apply Error EvalError RangeError ReferenceError SyntaxError TypeError
URIError AggregateError SuppressedError RegExp construct ownKeys [Symbol.iterator]
Exception Global Instance Memory Module Suspending Table Tag
getCanonicalLocales Collator compare resolvedOptions supportedLocalesOf DateTimeFormat format formatRange formatRangeToParts formatToParts DisplayNames
ListFormat Locale getCalendars getCollations getHourCycles getNumberingSystems getTextInfo getTimeZones getWeekInfo maximize minimize NumberFormat
PluralRules select RelativeTimeFormat
instant timeZoneId plainDateTimeISO zonedDateTimeISO plainDateISO plainTimeISO PlainDate PlainTime PlainDateTime ZonedDateTime Duration Instant
PlainYearMonth PlainMonthDay toPlainYearMonth toPlainMonthDay subtract withCalendar until since equals toPlainDateTime toZonedDateTime withPlainTime
toPlainDate toPlainTime withTimeZone startOfDay getTimeZoneTransition toInstant negated total fromEpochMilliseconds fromEpochNanoseconds
toZonedDateTimeISO toTemporalInstant customSections exports imports`)

// Those that may change only what the evaluation has made (kRequiresRuntimeChecks).
var ownBuiltins = wordSet(`next add clear delete fill pop push reverse shift unshift sort splice set
setDate setFullYear setHours setMilliseconds setMinutes setMonth setSeconds setTime setUTCDate setUTCFullYear setUTCHours setUTCMilliseconds
setUTCMinutes setUTCMonth setUTCSeconds setYear use dispose adopt defer move disposeAsync test exec
[Symbol.match] [Symbol.matchAll] [Symbol.replace] [Symbol.search] [Symbol.split]`)

var regExpFlags = wordSet(`flags global hasIndices ignoreCase multiline dotAll unicode unicodeSets sticky`)

// Getters that V8's list doesn't have.
var impureGetters = wordSet(`__proto__ source description maxByteLength resizable detached growable [Symbol.toStringTag]`)

// makers return an object that is new.
var makers = wordSet(`create entries getOwnPropertyDescriptor getOwnPropertyDescriptors getOwnPropertyNames getOwnPropertySymbols groupBy keys values
Array from of concat flat flatMap slice toReversed toSorted toSpliced with filter map subarray split match matchAll exec parse bind next ownKeys
[Symbol.iterator] Error EvalError RangeError ReferenceError SyntaxError TypeError URIError AggregateError construct`)

func isCollection(o *value.Object) bool {
	switch o.Data.(type) {
	case *value.JSMap, *value.JSSet, *value.JSWeakMap, *value.JSWeakSet:
		return true
	}
	return false
}

// pureHost reports whether fn, one of the host's, has no side effect: what Blink's
// interfaces have as an attribute, or as [Affects=Nothing].
func (k *checks) pureHost(fn *value.Function, this V) bool {
	of := ""
	if fn.HomeObj != nil {
		of = k.in.ClassName(value.FromObject(fn.HomeObj))
	}
	if of == "Function" { // one of the interface itself
		if d := fn.HomeObj.GetOwnDescriptor("prototype"); d != nil && d.Value.IsObject() {
			of = k.in.ClassName(d.Value)
		}
	}
	name := fn.Name
	if name == "" {
		if name = k.in.ownName(fn); name == "" {
			name = k.in.shown[fn]
		}
	}
	if get, ok := strings.CutPrefix(name, "get "); ok {
		return !(get == "body" && (of == "Request" || of == "Response"))
	}
	if name == "get" && of == "" || of == "Object" && pureTraps[name] || fn.HomeObj == nil && pureAlone[name] {
		return true
	}
	if l, ok := pureIn[name]; ok {
		return slices.Contains(l, of) || this.IsObject() && slices.Contains(l, k.in.Interface(k.in.curCtx(), this)) // a method may be of an object literal of ours
	}
	return pureHostFunctions[name]
}

// pureAlone are functions that are no methods: of the console, and what our own getters
// and proxies are made of.
var pureAlone = wordSet(`keys values $ $$ $x getEventListeners location origin navigation_ trapGet`)

// pureTraps are methods of an object literal of ours: accessors, what a proxy asks to
// read, and the text of the console's functions.
var pureTraps = wordSet(`get has ownKeys getOwnPropertyDescriptor getPrototypeOf isExtensible toString`)

var pureHostFunctions = wordSet(`getElementById getSelection querySelector querySelectorAll atob btoa canParse checkVisibility cloneRange closest
compareBoundaryPoints compareDocumentPosition comparePoint computedStyleMap contains containsNode createRange escape flipX flipY fromFloat32Array
fromFloat64Array fromMatrix fromPoint fromQuad fromRect getAttribute getAttributeNS getAttributeNames getBoundingClientRect getBounds getClientRect
getClientRects getComputedStyle getElementsByClassName getElementsByName getElementsByTagName getElementsByTagNameNS getHTML getItem getNamedItem
getNamedItemNS getPropertyPriority getPropertyValue getRootNode hasAttribute hasAttributeNS hasAttributes hasChildNodes hasFocus intersectsNode
inverse isDefaultNamespace isEqualNode isPointInRange isSameNode item lookupNamespaceURI lookupPrefix matchMedia matches matrixTransform namedItem
rotateAxisAngle rotateFromVector scale3d scaleNonUniform skewX skewY substringData supports toFloat32Array toFloat64Array toJSON transformPoint
webkitMatchesSelector getName getTimezoneOffset getEntries getEntriesByName getEntriesByType getBBox`)

// pureIn are the interfaces that have such a function, where others have one of the same
// name that does something.
var pureIn = map[string][]string{
	"get":       {"CustomElementRegistry", "StylePropertyMapReadOnly", "StylePropertyMap", "URLSearchParams"},
	"getAll":    {"StylePropertyMapReadOnly", "StylePropertyMap", "URLSearchParams"},
	"has":       {"StylePropertyMapReadOnly", "StylePropertyMap", "URLSearchParams"},
	"key":       {"Storage"},
	"now":       {"Performance"},
	"parse":     {"URL"},
	"check":     {"FontFaceSet"},
	"multiply":  {"DOMMatrixReadOnly", "DOMMatrix"},
	"rotate":    {"DOMMatrixReadOnly", "DOMMatrix"},
	"scale":     {"DOMMatrixReadOnly", "DOMMatrix"},
	"translate": {"DOMMatrixReadOnly", "DOMMatrix"},
}

func isIterator(o *value.Object) bool {
	switch o.Data.(type) {
	case *arrayIter, *collIter, *stringIter:
		return true
	}
	return false
}
