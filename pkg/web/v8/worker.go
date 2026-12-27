package v8

import (
	"context"
	"encoding/binary"
	"math"
	"math/big"
	"strconv"
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// d8's Worker: each one runs on its own goroutine with its own isolate.
// Messages are cloned. A SharedArrayBuffer is the same backing store on both
// sides, which is what Atomics.wait and notify need.

type d8Worker struct {
	mu      sync.Mutex
	in      []clone
	out     []clone
	inSig   chan struct{}
	outSig  chan struct{}
	done    chan struct{}
	cancel  context.CancelFunc
	running bool
	onmsg   V
	parent  *Isolate
	child   *Isolate
}

type agentWait struct {
	at    int
	wake  chan struct{} // set for Atomics.wait
	iso   *Isolate
	async waiter // set for Atomics.waitAsync
	gone  bool
}

var (
	waitMu      sync.Mutex
	sharedWaits = map[any][]*agentWait{}
)

// waitKey is what those who wait in the same memory have in common.
func waitKey(b *value.JSArrayBuffer) any {
	if b.Block != nil {
		return b.Block
	}
	return b
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func addAsync(iso *Isolate, w waiter) {
	waitMu.Lock()
	sharedWaits[waitKey(w.buf)] = append(sharedWaits[waitKey(w.buf)], &agentWait{at: w.at, iso: iso, async: w})
	waitMu.Unlock()
}

func dropIsolateWaits(iso *Isolate) {
	waitMu.Lock()
	for buf, list := range sharedWaits {
		left := list[:0]
		for _, a := range list {
			if a.iso == iso {
				continue
			}
			left = append(left, a)
		}
		if len(left) == 0 {
			delete(sharedWaits, buf)
		} else {
			sharedWaits[buf] = left
		}
	}
	waitMu.Unlock()
}

func dropAsync(w waiter) {
	waitMu.Lock()
	list := sharedWaits[waitKey(w.buf)]
	left := list[:0]
	for _, a := range list {
		if a.async.id == w.id && a.iso != nil {
			continue
		}
		left = append(left, a)
	}
	if len(left) == 0 {
		delete(sharedWaits, waitKey(w.buf))
	} else {
		sharedWaits[waitKey(w.buf)] = left
	}
	waitMu.Unlock()
}

func notifyShared(iso *Isolate, ctx Ctx, buf *value.JSArrayBuffer, at int, n float64) int {
	buf.Lock()
	defer buf.Unlock()
	return wake(iso, ctx, waitKey(buf), at, n)
}

// wake wakes up to n of those who wait at the place at of key, which is locked.
func wake(iso *Isolate, ctx Ctx, key any, at int, n float64) int {
	waitMu.Lock()
	list := sharedWaits[key]
	woken := 0
	left := list[:0]
	for _, a := range list {
		if a.gone || a.at != at || float64(woken) >= n {
			if !a.gone {
				left = append(left, a)
			}
			continue
		}
		a.gone = true
		woken++
		if a.wake != nil {
			close(a.wake)
			continue
		}
		if a.iso == iso {
			a.iso.removeWaiter(a.async)
			a.async.resolve(ctx, str("ok"))
			continue
		}
		a.iso.pendMu.Lock()
		a.iso.pending = append(a.iso.pending, a.async)
		a.iso.pendMu.Unlock()
		signal(a.iso.wake)
	}
	if len(left) == 0 {
		delete(sharedWaits, key)
	} else {
		sharedWaits[key] = left
	}
	waitMu.Unlock()
	return woken
}

func (iso *Isolate) removeWaiter(w waiter) {
	iso.waiters = dropOne(iso.waiters, w)
}

func dropOne(list []waiter, w waiter) []waiter {
	for i, x := range list {
		if x.id == w.id {
			return append(list[:i], list[i+1:]...)
		}
	}
	return list
}

func (iso *Isolate) settleShared(ctx Ctx) {
	if iso == nil {
		return
	}
	iso.pendMu.Lock()
	got := iso.pending
	iso.pending = nil
	iso.pendMu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	for _, w := range got {
		iso.waiters = dropOne(iso.waiters, w)
		if w.resolve != nil {
			w.resolve(ctx, str("ok"))
		}
	}
}

func waitShared(ctx Ctx, iso *Isolate, ta *value.JSTypedArray, i int, v V, t float64) (V, error) {
	d := time.Duration(-1)
	if ms := math.Max(t, 0); ms < 1e12 {
		d = time.Duration(ms * float64(time.Millisecond))
	}
	at := ta.ByteOffset + i*ta.BytesPerElement
	said, err := waitAt(ctx, ta.Buffer, waitKey(ta.Buffer), at, d, func() bool { return sharedBits(ta, i) == toBits(ta, v) })
	return str(said), err
}

// waitAt waits at the place at of key, for d or, if that is negative, until it is
// woken, if same still says that the value there is the one that the script knows.
func waitAt(ctx Ctx, lock sync.Locker, key any, at int, d time.Duration, same func() bool) (string, error) {
	wake := make(chan struct{})
	lock.Lock()
	if !same() {
		lock.Unlock()
		return "not-equal", nil
	}
	waitMu.Lock()
	sharedWaits[key] = append(sharedWaits[key], &agentWait{at: at, wake: wake})
	waitMu.Unlock()
	lock.Unlock()
	// notify takes the lock before it looks for waiters, so a notify that lands
	// between the value check and the registration cannot be missed.

	var timeout <-chan time.Time
	if d >= 0 {
		tm := time.NewTimer(d)
		defer tm.Stop()
		timeout = tm.C
	}
	select {
	case <-wake:
		return "ok", nil
	case <-timeout:
		if !forgetSync(key, wake) { // notify has counted this one
			return "ok", nil
		}
		return "timed-out", nil
	case <-ctx.Done():
		forgetSync(key, wake)
		return "", ctx.Err()
	}
}

// sharedBits reads the waited element. The caller holds buf's lock, so this
// does not call GetElement, which takes the same lock.
func sharedBits(ta *value.JSTypedArray, i int) uint64 {
	off := ta.ByteOffset + i*ta.BytesPerElement
	b := ta.Buffer.Data[off : off+ta.BytesPerElement]
	if ta.IsBig() {
		return binary.LittleEndian.Uint64(b)
	}
	return uint64(int64(int32(binary.LittleEndian.Uint32(b))))
}

func newBig(s string) (*big.Int, bool) {
	return new(big.Int).SetString(s, 10)
}

// forgetSync reports whether the waiter was still there.
func forgetSync(key any, wake chan struct{}) (found bool) {
	waitMu.Lock()
	defer waitMu.Unlock()
	list := sharedWaits[key]
	left := list[:0]
	for _, a := range list {
		if a.wake == wake {
			found = true
			continue
		}
		left = append(left, a)
	}
	if len(left) == 0 {
		delete(sharedWaits, key)
	} else {
		sharedWaits[key] = left
	}
	return found
}

// clone is a message copied out of one isolate, ready for another.
type clone struct {
	kind value.Kind
	b    bool
	n    float64
	s    string
	big  string
	obj  *cloneObj
	none bool // worker ended with no message
}

type cloneObj struct {
	array    bool
	elems    []clone
	keys     []string
	vals     []clone
	buf      *value.JSArrayBuffer
	bytes    []byte
	shared   bool
	view     string
	off      int
	length   int
	track    bool
	max      int
	growable bool
}

func (iso *Isolate) installWorker() {
	proto := iso.newObj(iso.objProto)
	iso.ctor("Worker", 1, proto, nil, func(ctx Ctx, nt V, a []V) (V, error) {
		src, err := iso.workerSource(ctx, a)
		if err != nil {
			return V{}, err
		}
		o, err := iso.newFrom(ctx, nt, proto)
		if err != nil {
			return V{}, err
		}
		w := &d8Worker{
			inSig: make(chan struct{}, 1), outSig: make(chan struct{}, 1),
			done: make(chan struct{}), running: true, parent: iso,
		}
		o.Data = w
		iso.kids = append(iso.kids, w)
		wctx, cancel := context.WithCancel(context.Background())
		w.cancel = cancel
		start := iso.Start
		if start == nil {
			start = func(fn func()) { fn() }
		}
		start(func() { w.run(wctx, iso, src) })
		return value.FromObject(o), nil
	})
	need := func(this V) (*d8Worker, error) {
		if this.Kind() == value.KindObject && this.Obj() != nil {
			if w, ok := this.Obj().Data.(*d8Worker); ok {
				return w, nil
			}
		}
		return nil, iso.typeError("Worker method called on an incompatible receiver")
	}
	iso.method(proto, "postMessage", 1, func(ctx Ctx, this V, a []V) (V, error) {
		w, err := need(this)
		if err != nil {
			return V{}, err
		}
		if len(a) < 1 {
			return V{}, iso.throw("Error", "Invalid argument")
		}
		if err := iso.checkTransfer(arg(a, 1)); err != nil {
			return V{}, err
		}
		msg, err := iso.cloneValue(ctx, arg(a, 0), arg(a, 1), map[any]clone{})
		if err != nil {
			return V{}, err
		}
		w.mu.Lock()
		if w.running {
			w.in = append(w.in, msg)
		}
		w.mu.Unlock()
		signal(w.inSig)
		return V{}, nil
	})
	iso.method(proto, "getMessage", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		w, err := need(this)
		if err != nil {
			return V{}, err
		}
		for {
			iso.settleShared(ctx)
			w.mu.Lock()
			if len(w.out) > 0 {
				msg := w.out[0]
				w.out = w.out[1:]
				w.mu.Unlock()
				if msg.none {
					return V{}, nil
				}
				return iso.unclone(msg)
			}
			running := w.running
			w.mu.Unlock()
			if !running {
				return V{}, nil
			}
			select {
			case <-w.outSig:
			case <-iso.wake:
			case <-w.done:
			case <-ctx.Done():
				return V{}, ctx.Err()
			}
		}
	})
	iso.method(proto, "terminate", 0, func(_ Ctx, this V, _ []V) (V, error) {
		w, err := need(this)
		if err != nil {
			return V{}, err
		}
		w.stop()
		return V{}, nil
	})
	iso.method(proto, "terminateAndWait", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		w, err := need(this)
		if err != nil {
			return V{}, err
		}
		w.stop()
		select {
		case <-w.done:
		case <-ctx.Done():
			return V{}, ctx.Err()
		}
		return V{}, nil
	})
	proto.Define("onmessage", value.FromAccessor(&value.Accessor{
		Get: iso.fn("get onmessage", 0, func(_ Ctx, this V, _ []V) (V, error) {
			w, err := need(this)
			if err != nil {
				return V{}, err
			}
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.onmsg.Kind() == kindUndef {
				return value.Null(), nil
			}
			return w.onmsg, nil
		}),
		Set: iso.fn("set onmessage", 1, func(_ Ctx, this V, a []V) (V, error) {
			w, err := need(this)
			if err != nil {
				return V{}, err
			}
			w.mu.Lock()
			w.onmsg = arg(a, 0)
			w.mu.Unlock()
			signal(iso.wake)
			return V{}, nil
		}),
	}), value.HiddenFlags)
}

func (iso *Isolate) workerSource(ctx Ctx, a []V) (string, error) {
	src := arg(a, 0)
	if src.Kind() != value.KindString && src.Kind() != value.KindFunction {
		return "", iso.throw("Error", "1st argument must be a string or a function")
	}
	kind := "file"
	var args V
	if opt := arg(a, 1); opt.IsObject() {
		tv, err := ignition.GetV(ctx, iso, opt, "type")
		if err != nil {
			return "", err
		}
		if tv.Kind() != kindUndef {
			ts, err := ignition.ToStr(ctx, iso, tv)
			if err != nil {
				return "", err
			}
			switch ts {
			case "classic":
				kind = "file"
			case "string":
				kind = "string"
			case "function":
				kind = "function"
			default:
				return "", iso.throw("Error", "Invalid argument")
			}
		}
		args, err = ignition.GetV(ctx, iso, opt, "arguments")
		if err != nil {
			return "", err
		}
	}
	switch kind {
	case "function":
		if src.Kind() != value.KindFunction {
			return "", iso.throw("Error", "Invalid argument")
		}
		text := "(" + functionSource(src.Fn()) + ")("
		if args.Kind() == value.KindArray && args.Arr() != nil {
			arr := args.Arr()
			for i := 0; i < arr.Len(); i++ {
				if i > 0 {
					text += ","
				}
				item, err := ignition.GetV(ctx, iso, args, strconv.Itoa(i))
				if err != nil {
					return "", err
				}
				js, err := iso.stringify(ctx, item, V{}, V{})
				if err != nil {
					return "", err
				}
				if len(text)+len(js.Str()) > 1<<28 {
					return "", iso.throw("Error", "String limit exceeded")
				}
				text += js.Str()
			}
		} else if args.Kind() != kindUndef {
			return "", iso.throw("Error", "'arguments' must be an array")
		}
		return text + ")", nil
	case "string":
		if src.Kind() != value.KindString {
			return "", iso.throw("Error", "Invalid argument")
		}
		return src.Str(), nil
	default:
		if src.Kind() != value.KindString {
			return "", iso.throw("Error", "Invalid argument")
		}
		if iso.ReadFile == nil {
			return "", iso.throw("Error", "Error loading file")
		}
		text, err := iso.ReadFile(src.Str())
		if err != nil {
			return "", iso.throw("Error", "Error loading file")
		}
		return text, nil
	}
}

func (iso *Isolate) evalWorker(ctx context.Context, src string) error {
	prog, err := ast.ParseWith(src, iso.parseOptions())
	if err != nil {
		return err
	}
	ba := ignition.CompileScript(prog, "unnamed", ast.Options{})
	fn := ignition.NewClosure(ba, nil)
	_, err = ignition.Run(ctx, iso, fn, iso.global.Self(), nil)
	return err
}

// reportWorkerError calls globalThis.onerror. It returns true when the handler
// says the error was handled, so the worker keeps running.
func (iso *Isolate) reportWorkerError(ctx context.Context, err error, src string) bool {
	on, _ := iso.GetGlobal("onerror")
	if !on.IsCallable() {
		return false
	}
	_, line, col := iso.Where(err)
	msg := err.Error()
	v, callErr := iso.Call(ctx, on, iso.global.Self(), []V{str(msg), str("unnamed"), value.Smi(int32(line)), value.Smi(int32(col))})
	return callErr == nil && v.Kind() == value.KindBool && v.Bool()
}

func (iso *Isolate) nextWaiter() (time.Duration, bool) {
	var soon time.Time
	for _, w := range iso.waiters {
		if w.until.IsZero() {
			continue
		}
		if soon.IsZero() || w.until.Before(soon) {
			soon = w.until
		}
	}
	if soon.IsZero() {
		return 0, false
	}
	d := time.Until(soon)
	if d < 0 {
		d = 0
	}
	return d, true
}

func (w *d8Worker) stop() {
	w.mu.Lock()
	w.running = false
	w.mu.Unlock()
	if w.cancel != nil {
		w.cancel()
	}
	signal(w.inSig)
	signal(w.outSig)
}

func (w *d8Worker) run(ctx context.Context, parent *Isolate, src string) {
	defer close(w.done)
	defer func() {
		w.mu.Lock()
		child := w.child
		w.running = false
		w.out = append(w.out, clone{none: true})
		w.mu.Unlock()
		if child != nil {
			dropIsolateWaits(child)
		}
		signal(w.outSig)
		if parent != nil {
			signal(parent.wake)
		}
	}()
	child := NewIsolate(parent.cfg)
	w.mu.Lock()
	w.child = child
	w.mu.Unlock()
	child.Start = parent.Start
	child.ScriptCache = parent.ScriptCache
	child.ReadFile = parent.ReadFile
	child.PrepareWorker = parent.PrepareWorker
	child.ModuleHost = parent.ModuleHost
	if parent.PrepareWorker != nil {
		parent.PrepareWorker(child)
	}
	child.installWorkerSide(w)
	if err := child.evalWorker(ctx, src); err != nil {
		if !child.reportWorkerError(ctx, err, src) {
			return
		}
	}
	_ = child.DrainMicrotasks(ctx)
	on, _ := child.GetGlobal("onmessage")
	if !on.IsCallable() {
		return
	}
	for {
		if ctx.Err() != nil {
			return
		}
		child.settleShared(ctx)
		if err := child.DrainMicrotasks(ctx); err != nil {
			return
		}
		if n := child.DeliverWorkerMessages(ctx); n > 0 {
			continue
		}
		w.mu.Lock()
		if len(w.in) == 0 {
			running := w.running
			w.mu.Unlock()
			if !running {
				return
			}
			var timeout <-chan time.Time
			if d, ok := child.nextWaiter(); ok {
				tm := time.NewTimer(d)
				defer tm.Stop()
				timeout = tm.C
			}
			select {
			case <-w.inSig:
			case <-child.wake:
			case <-timeout:
			case <-ctx.Done():
				return
			}
			continue
		}
		msg := w.in[0]
		w.in = w.in[1:]
		w.mu.Unlock()
		data, err := child.unclone(msg)
		if err != nil {
			return
		}
		on, _ = child.GetGlobal("onmessage")
		if !on.IsCallable() {
			continue
		}
		ev := child.newObj(child.objProto)
		ev.Set("data", data)
		if _, err := child.Call(ctx, on, child.global.Self(), []V{value.FromObject(ev)}); err != nil {
			if ctx.Err() != nil {
				return
			}
			child.reportWorkerError(ctx, err, "")
		}
		_ = child.DrainMicrotasks(ctx)
	}
}

func (iso *Isolate) installWorkerSide(w *d8Worker) {
	iso.RegisterHostFunc("postMessage", func(ctx context.Context, _ V, a []V) (V, error) {
		if len(a) < 1 {
			return V{}, iso.throw("Error", "Invalid argument")
		}
		if err := iso.checkTransfer(arg(a, 1)); err != nil {
			return V{}, err
		}
		msg, err := iso.cloneValue(ctx, arg(a, 0), arg(a, 1), map[any]clone{})
		if err != nil {
			return V{}, err
		}
		w.mu.Lock()
		w.out = append(w.out, msg)
		w.mu.Unlock()
		signal(w.outSig)
		if w.parent != nil {
			signal(w.parent.wake)
		}
		return V{}, nil
	})
	iso.RegisterHostFunc("close", func(context.Context, V, []V) (V, error) {
		w.stop()
		return V{}, nil
	})
	iso.RegisterHostFunc("importScripts", func(ctx context.Context, _ V, a []V) (V, error) {
		for _, name := range a {
			if iso.ReadFile == nil {
				return V{}, iso.throw("Error", "Error loading file")
			}
			text, err := iso.ReadFile(name.ToString())
			if err != nil {
				return V{}, iso.throw("Error", "Error loading file")
			}
			if _, err := iso.EvalNamed(ctx, text, name.ToString()); err != nil {
				return V{}, err
			}
		}
		return V{}, nil
	})
}

// DeliverWorkerMessages calls onmessage for workers whose handler is set.
// Messages stay queued for getMessage when no handler is set.
func (iso *Isolate) DeliverWorkerMessages(ctx Ctx) int {
	n := 0
	for _, w := range iso.kids {
		w.mu.Lock()
		cb := w.onmsg
		w.mu.Unlock()
		if !cb.IsCallable() {
			continue
		}
		for {
			w.mu.Lock()
			if len(w.out) == 0 || w.out[0].none {
				w.mu.Unlock()
				break
			}
			msg := w.out[0]
			w.out = w.out[1:]
			w.mu.Unlock()
			data, err := iso.unclone(msg)
			if err != nil {
				break
			}
			ev := iso.newObj(iso.objProto)
			ev.Set("data", data)
			_, _ = iso.Call(ctx, cb, iso.global.Self(), []V{value.FromObject(ev)})
			n++
		}
	}
	return n
}

// WorkersWaiting reports whether a worker with an onmessage handler is still running.
func (iso *Isolate) WorkersWaiting() bool {
	for _, w := range iso.kids {
		w.mu.Lock()
		busy := w.running && w.onmsg.IsCallable()
		w.mu.Unlock()
		if busy {
			return true
		}
	}
	return false
}

func (iso *Isolate) cloneValue(ctx Ctx, v, transfer V, seen map[any]clone) (clone, error) {
	switch v.Kind() {
	case value.KindUndefined:
		return clone{kind: value.KindUndefined}, nil
	case value.KindNull:
		return clone{kind: value.KindNull}, nil
	case value.KindBool:
		return clone{kind: value.KindBool, b: v.Bool()}, nil
	case value.KindSmi, value.KindNumber:
		return clone{kind: value.KindNumber, n: v.ToNumber()}, nil
	case value.KindString:
		return clone{kind: value.KindString, s: v.Str()}, nil
	case value.KindBigInt:
		return clone{kind: value.KindBigInt, big: v.Big().String()}, nil
	case value.KindFunction, value.KindSymbol:
		return clone{}, iso.throw("Error", "Could not serialize")
	}
	if v.Kind() == value.KindArray && v.Arr() != nil {
		a := v.Arr()
		if c, ok := seen[a]; ok {
			return c, nil
		}
		out := clone{kind: value.KindArray, obj: &cloneObj{array: true}}
		seen[a] = out
		for i := 0; i < a.Len(); i++ {
			el, ok := a.GetOwn(i)
			if !ok {
				out.obj.elems = append(out.obj.elems, clone{kind: value.KindHole})
				continue
			}
			c, err := iso.cloneValue(ctx, el, transfer, seen)
			if err != nil {
				return clone{}, err
			}
			out.obj.elems = append(out.obj.elems, c)
		}
		return out, nil
	}
	if v.Kind() != value.KindObject || v.Obj() == nil {
		return clone{}, iso.throw("Error", "Could not clone")
	}
	o := v.Obj()
	if c, ok := seen[o]; ok {
		return c, nil
	}
	if o.IsError {
		msg, _ := o.Get("message")
		cause, hasCause := o.Get("cause")
		name := "Error"
		if n, ok := o.Get("name"); ok && n.Kind() == value.KindString {
			name = n.Str()
		}
		out := clone{kind: value.KindObject, obj: &cloneObj{view: "Error:" + name}}
		seen[o] = out
		mc, err := iso.cloneValue(ctx, msg, transfer, seen)
		if err != nil {
			return clone{}, err
		}
		out.obj.vals = append(out.obj.vals, mc)
		if hasCause {
			cc, err := iso.cloneValue(ctx, cause, transfer, seen)
			if err != nil {
				return clone{}, err
			}
			out.obj.keys = []string{"cause"}
			out.obj.vals = append(out.obj.vals, cc)
		}
		if st, err := ignition.GetV(ctx, iso, v, "stack"); err == nil && st.Kind() == value.KindString {
			out.obj.keys = append(out.obj.keys, "stack")
			out.obj.vals = append(out.obj.vals, clone{kind: value.KindString, s: st.Str()})
		}
		return out, nil
	}
	if b := o.ArrayBufferData(); b != nil {
		if transferHas(transfer, v) && b.Shared {
			return clone{}, iso.throw("Error", "Could not clone: SharedArrayBuffer cannot be transferred")
		}
		if b.Shared {
			return clone{kind: value.KindObject, obj: &cloneObj{buf: b, shared: true, max: b.MaxByteLength, growable: b.Growable}}, nil
		}
		if len(b.Data) > 1<<20 {
			return clone{}, iso.throw("Error", "ArrayBuffer could not be cloned")
		}
		cp := append([]byte(nil), b.Data...)
		max, grow := b.MaxByteLength, b.Growable
		if transferHas(transfer, v) {
			b.Data = nil
			b.Detached = true
		}
		return clone{kind: value.KindObject, obj: &cloneObj{bytes: cp, max: max, growable: grow}}, nil
	}
	if ta := o.TypedArrayData(); ta != nil {
		if _, ok := ta.Bounds(); !ok {
			return clone{}, iso.typeError("Cannot serialize a detached or out-of-bounds TypedArray")
		}
		if ta.Buffer != nil && ta.Buffer.Shared {
			return clone{kind: value.KindObject, obj: &cloneObj{buf: ta.Buffer, shared: true, view: ta.Kind, off: ta.ByteOffset, length: ta.Length, track: ta.Track, max: ta.Buffer.MaxByteLength, growable: ta.Buffer.Growable}}, nil
		}
		var raw []byte
		max, grow := 0, false
		if ta.Buffer != nil {
			raw = append([]byte(nil), ta.Buffer.Data...)
			max, grow = ta.Buffer.MaxByteLength, ta.Buffer.Growable
			if ta.BufferObj != nil && transferHas(transfer, value.FromObject(ta.BufferObj)) {
				ta.Buffer.Data = nil
				ta.Buffer.Detached = true
			}
		}
		return clone{kind: value.KindObject, obj: &cloneObj{bytes: raw, view: ta.Kind, off: ta.ByteOffset, length: ta.Length, track: ta.Track, max: max, growable: grow}}, nil
	}
	if dv := o.DataViewData(); dv != nil {
		if _, ok := dv.Bounds(); !ok {
			return clone{}, iso.typeError("Cannot serialize a detached or out-of-bounds DataView")
		}
		if dv.Buffer != nil && dv.Buffer.Shared {
			return clone{kind: value.KindObject, obj: &cloneObj{buf: dv.Buffer, shared: true, view: "DataView", off: dv.ByteOffset, length: dv.ByteLength, track: dv.Track}}, nil
		}
		var raw []byte
		max, grow := 0, false
		if dv.Buffer != nil {
			raw = append([]byte(nil), dv.Buffer.Data...)
			max, grow = dv.Buffer.MaxByteLength, dv.Buffer.Growable
			if dv.BufferObj != nil && transferHas(transfer, value.FromObject(dv.BufferObj)) {
				dv.Buffer.Data = nil
				dv.Buffer.Detached = true
			}
		}
		return clone{kind: value.KindObject, obj: &cloneObj{bytes: raw, view: "DataView", off: dv.ByteOffset, length: dv.ByteLength, track: dv.Track, max: max, growable: grow}}, nil
	}
	out := clone{kind: value.KindObject, obj: &cloneObj{}}
	seen[o] = out
	for _, k := range o.OwnKeys(false) {
		pv, err := ignition.GetV(ctx, iso, v, k)
		if err != nil {
			return clone{}, err
		}
		c, err := iso.cloneValue(ctx, pv, transfer, seen)
		if err != nil {
			return clone{}, err
		}
		out.obj.keys = append(out.obj.keys, k)
		out.obj.vals = append(out.obj.vals, c)
	}
	return out, nil
}

func (iso *Isolate) checkTransfer(transfer V) error {
	if transfer.Kind() == kindUndef {
		return nil
	}
	if transfer.Kind() != value.KindArray || transfer.Arr() == nil {
		return iso.throw("Error", "Transfer list must be an Array or undefined")
	}
	a := transfer.Arr()
	for i := 0; i < a.Len(); i++ {
		x := a.GetIndex(i)
		if x.Kind() != value.KindObject || x.Obj() == nil || x.Obj().ArrayBufferData() == nil || x.Obj().ArrayBufferData().Shared {
			return iso.throw("Error", "Transfer array elements must be an ArrayBuffer")
		}
	}
	return nil
}

func transferHas(transfer, v V) bool {
	if transfer.Kind() != value.KindArray || transfer.Arr() == nil {
		return false
	}
	a := transfer.Arr()
	for i := 0; i < a.Len(); i++ {
		if a.GetIndex(i) == v {
			return true
		}
	}
	// Value equality may not compare object identity. Compare pointers.
	for i := 0; i < a.Len(); i++ {
		x := a.GetIndex(i)
		if x.Kind() == value.KindObject && v.Kind() == value.KindObject && x.Obj() == v.Obj() {
			return true
		}
	}
	return false
}

func (iso *Isolate) unclone(c clone) (V, error) {
	switch c.kind {
	case value.KindUndefined:
		return V{}, nil
	case value.KindNull:
		return value.Null(), nil
	case value.KindBool:
		return value.FromBool(c.b), nil
	case value.KindNumber:
		return value.FromNumber(c.n), nil
	case value.KindString:
		return value.FromString(c.s), nil
	case value.KindBigInt:
		n, ok := newBig(c.big)
		if !ok {
			return V{}, iso.throw("Error", "Could not deserialize")
		}
		return value.FromBigInt(n), nil
	case value.KindHole:
		return V{}, nil
	case value.KindArray:
		elems := make([]V, len(c.obj.elems))
		for i, el := range c.obj.elems {
			if el.kind == value.KindHole {
				elems[i] = value.Hole()
				continue
			}
			v, err := iso.unclone(el)
			if err != nil {
				return V{}, err
			}
			elems[i] = v
		}
		return iso.array(elems), nil
	case value.KindObject:
		if c.obj == nil {
			return V{}, iso.throw("Error", "Could not deserialize")
		}
		if strings.HasPrefix(c.obj.view, "Error:") {
			msg := ""
			if len(c.obj.vals) > 0 {
				mv, err := iso.unclone(c.obj.vals[0])
				if err != nil {
					return V{}, err
				}
				msg = mv.ToString()
			}
			ev := iso.MakeError(strings.TrimPrefix(c.obj.view, "Error:"), msg)
			for i, k := range c.obj.keys {
				cv, err := iso.unclone(c.obj.vals[i+1])
				if err != nil {
					return V{}, err
				}
				ev.Obj().Define(k, cv, value.HiddenFlags)
			}
			return ev, nil
		}
		if c.obj.view == "DataView" {
			bufObj, err := iso.bufferObject(c.obj)
			if err != nil {
				return V{}, err
			}
			o := iso.newObj(iso.dvProto)
			o.Data = &value.JSDataView{Buffer: bufObj.ArrayBufferData(), BufferObj: bufObj, ByteOffset: c.obj.off, ByteLength: c.obj.length, Track: c.obj.track}
			return value.FromObject(o), nil
		}
		if c.obj.view != "" {
			bufObj, err := iso.bufferObject(c.obj)
			if err != nil {
				return V{}, err
			}
			o := iso.newObj(iso.taProtos[c.obj.view])
			o.Exotic = true
			o.Data = &value.JSTypedArray{Kind: c.obj.view, Buffer: bufObj.ArrayBufferData(), BufferObj: bufObj, ByteOffset: c.obj.off, Length: c.obj.length, BytesPerElement: typedSize(c.obj.view), Track: c.obj.track}
			return value.FromObject(o), nil
		}
		if c.obj.buf != nil || c.obj.bytes != nil || c.obj.shared {
			o, err := iso.bufferObject(c.obj)
			if err != nil {
				return V{}, err
			}
			return value.FromObject(o), nil
		}
		o := iso.newObj(iso.objProto)
		for i, k := range c.obj.keys {
			v, err := iso.unclone(c.obj.vals[i])
			if err != nil {
				return V{}, err
			}
			o.Set(k, v)
		}
		return value.FromObject(o), nil
	}
	return V{}, iso.throw("Error", "Could not deserialize")
}

func (iso *Isolate) bufferObject(c *cloneObj) (*value.Object, error) {
	if c.shared && c.buf != nil {
		o := iso.newObj(iso.sabProto)
		o.Data = c.buf
		return o, nil
	}
	o := iso.newObj(iso.abProto)
	max := c.max
	if max < len(c.bytes) {
		max = len(c.bytes)
	}
	b := &value.JSArrayBuffer{Data: append([]byte(nil), c.bytes...), MaxByteLength: max, Growable: c.growable}
	o.Data = b
	return o, nil
}
