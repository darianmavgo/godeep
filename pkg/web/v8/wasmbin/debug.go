package wasmbin

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
)

// The tools stop a function in a second copy of it, which is a module of its own: before
// each instruction it looks at a bit, and calls the engine if that is set. Its local
// variables, and what is on its stack, are in globals then. The module itself is as fast as
// ever but for a look at one global where each function begins, which says whether there may
// be a copy to go on in.

// Stops is what RelinkStops has added to a module.
type Stops struct {
	On    uint32 // the global that has the functions look for their copies
	Entry uint32 // the one that has each copy call the engine where it begins
	Table uint32 // the copies: that of function i (of the module's own) is at i+1, and the engine's at 0
	Start int    // the function to call once the module is there, or -1

	helpers map[[3]uint32]uint32 // functions that use a segment, by the instruction and its operands
}

// slots is how long the table of copies is.
func (m *Module) slots() uint64 { return uint64(len(m.Funcs)-m.Imported(Func)) + 1 }

func i32Const(n uint32) []byte {
	b := []byte{0x41}
	for v := int32(n); ; {
		c := byte(v & 0x7f)
		if v >>= 7; v == 0 && c&0x40 == 0 || v == -1 && c&0x40 != 0 {
			return append(b, c)
		}
		b = append(b, c|0x80)
	}
}

func ops(l ...[]byte) []byte { return bytes.Join(l, nil) }

// prologue is what own function i does first: go on in its copy, if there is to be one.
func (m *Module) prologue(s *Stops, i int) []byte {
	t := m.Funcs[m.Imported(Func)+i].Type
	slot, table := i32Const(uint32(i+1)), binary.AppendUvarint(nil, uint64(s.Table))
	b := ops(Op(0x23, s.On), []byte{0x04, 0x40},
		slot, []byte{0x25}, table, []byte{0xd1, 0x04, 0x40},
		i32Const(uint32(i)), i32Const(0), Op(0x11, uint32(len(m.Types))), table, []byte{0x0b},
		Op(0x23, s.On), []byte{0x04, 0x40})
	for n := range m.Types[t].Params {
		b = append(b, Op(0x20, uint32(n))...)
	}
	return ops(b, slot, Op(0x11, t), table, []byte{0x0f, 0x0b, 0x0b})
}

// Prologue is how long that is.
func (m *Module) Prologue(s *Stops, i int) int { return len(m.prologue(s, i)) }

// segments finds the instructions that use segments, which only the module itself has.
func (m *Module) segments(code []byte) (l [][3]uint32) {
	if !slices.ContainsFunc([]byte{8, 9, 12, 13}, func(c byte) bool { return bytes.Contains(code, []byte{0xfc, c}) }) {
		return nil
	}
	seen := map[[3]uint32]bool{}
	x := m.Inspect()
	for i := range x.Bodies {
		d := x.code(i)
		d.locals(func(int, ValType) {})
		for !d.bad && d.at < len(d.b) {
			op := d.op()
			from := d.at
			d.skip(op)
			if k, ok := segment(op, d.b[from:d.at]); ok && !d.bad && !seen[k] {
				seen[k] = true
				l = append(l, k)
			}
		}
	}
	return l
}

func segment(op uint32, args []byte) (k [3]uint32, ok bool) {
	r := &reader{b: args}
	switch op {
	case 0xfc08, 0xfc0c:
		return [3]uint32{op, uint32(r.uint()), uint32(r.uint())}, true
	case 0xfc09, 0xfc0d:
		return [3]uint32{op, uint32(r.uint())}, true
	}
	return k, false
}

// stops is what RelinkStops needs to know of the module.
func (m *Module) stops() (s *Stops, helpers [][3]uint32, code []byte) {
	s = &Stops{Table: uint32(len(m.Tables)), Start: -1, helpers: map[[3]uint32]uint32{}}
	for _, x := range m.sections {
		switch x.id {
		case 8:
			r := &reader{b: x.body}
			s.Start = int(r.uint())
		case 10:
			code = x.body
		}
	}
	helpers = m.segments(code)
	for i, k := range helpers {
		s.helpers[k] = uint32(len(m.Funcs) + i)
	}
	return s, helpers, code
}

func (m *Module) stopCode(s *Stops, helpers [][3]uint32, code []byte) []byte {
	r := &reader{b: code}
	n := r.count()
	out := binary.AppendUvarint(make([]byte, 0, len(code)+n*48), uint64(n+len(helpers)))
	for i := range n {
		size := r.count()
		body := &reader{b: r.b[:r.at+size], at: r.at}
		from := r.at
		r.at += size
		body.locals(func(int, ValType) {})
		p := m.prologue(s, i)
		out = binary.AppendUvarint(out, uint64(size+len(p)))
		out = append(append(append(out, r.b[from:body.at]...), p...), r.b[body.at:r.at]...)
	}
	for _, k := range helpers {
		b := []byte{0}
		if t := helperType(k[0]); len(t.Params) > 0 {
			b = append(b, 0x20, 0, 0x20, 1, 0x20, 2)
		}
		b = binary.AppendUvarint(append(b, 0xfc, byte(k[0])), uint64(k[1]))
		if k[0] == 0xfc08 || k[0] == 0xfc0c {
			b = binary.AppendUvarint(b, uint64(k[2]))
		}
		b = append(b, 0x0b)
		out = append(binary.AppendUvarint(out, uint64(len(b))), b...)
	}
	return out
}

func helperType(op uint32) FuncType {
	if op == 0xfc08 || op == 0xfc0c {
		return FuncType{Params: []ValType{I32, I32, I32}}
	}
	return FuncType{}
}

func (x *Info) code(i int) *code {
	b := x.Bodies[i]
	return &code{writer: &writer{Info: x, t: &Text{}}, reader: reader{b: x.Raw[:b.To], at: b.From}}
}

// skip passes what comes after op.
func (d *code) skip(op uint32) {
	d.args(op)
	d.line = d.line[:0]
}

// Value is where a copy keeps one of a function's values: the global with that index, or -1
// for one that can't be kept.
type Value struct {
	Type   ValType
	Global int
}

// Copy is a function that can stop.
type Copy struct {
	Bin []byte
	// Sites are the places where it can: offsets in the original. For each there is a bit in
	// the globals from Bits on, 32 in one.
	Sites  []int
	Bits   int
	Traps  int // the global that says whether the values are kept where a trap could come
	Active int // the global with the number of the call that runs, from 1
	Saved  int // that of the call whose values are in the globals
	Locals []Value
	Kept   []int    // all globals that have values
	Refs   []uint32 // functions of the original that have a RefName

	places [][2]int        // where instructions are here, and in the original
	stack  map[int][]Value // what is on the stack at an instruction
	under  map[int][]Value // and while a call goes on
}

// At is the place in the original of an offset in the copy, from its first instruction.
func (c *Copy) At(offset int) int {
	i, ok := slices.BinarySearchFunc(c.places, offset, func(p [2]int, at int) int { return p[0] - at })
	if !ok {
		i--
	}
	if i < 0 {
		return c.Sites[0]
	}
	return c.places[i][1]
}

// Stack is what is on the stack at a place in the original, or while the call there goes on.
func (c *Copy) Stack(at int, calls bool) []Value {
	if calls {
		return c.under[at]
	}
	return c.stack[at]
}

var errStops = errors.New("the function has something that can't be shown")

type block struct {
	op              uint32
	params, results []ValType
	height          int
	dead, unseen    bool // the code can't be reached; not even the block's beginning
}

// copier writes a Copy.
type copier struct {
	*code
	m       *Module
	c       *Copy
	b       *Builder
	out     []byte
	id      uint32
	params  int
	locals  []ValType // the function's own and then those for the stack
	mine    int       // how many are the function's
	my, hit uint32    // locals: the number of the call, and whether it stops where it is
	funcs   map[uint32]uint32
	globals map[uint32]uint32
	mirrors map[mirror]int
	stack   []ValType
	clean   int // so many of the stack are in their locals
	blocks  []block
	plain   bool
}

type mirror struct {
	depth int
	t     ValType
}

// CopyOf makes the copy of own function i of the module from, whose Stops are s. host has
// the functions "stop" and "again", both of two numbers: the first is id. If plain is set the copy
// doesn't stop anywhere.
func (m *Module) CopyOf(s *Stops, i int, from, host, name string, id uint32, plain bool) (*Copy, error) {
	x := m.Inspect()
	if i >= len(x.Bodies) {
		return nil, errStops
	}
	fn := m.Imported(Func) + i
	t := m.Types[m.Funcs[fn].Type]
	w := &copier{code: x.code(i), m: m, c: &Copy{stack: map[int][]Value{}, under: map[int][]Value{}}, b: &Builder{types: slices.Clone(m.Types)}, id: id,
		params: len(t.Params), funcs: map[uint32]uint32{}, globals: map[uint32]uint32{}, mirrors: map[mirror]int{}, plain: plain}
	w.locals = slices.Clone(t.Params)
	w.code.locals(func(_ int, t ValType) { w.locals = append(w.locals, t) })
	w.mine = len(w.locals)
	w.my, w.hit = w.local(I32), w.local(I32)

	b := w.b
	hook := b.Type(FuncType{Params: []ValType{I32, I32}})
	b.Import(host, "stop", Desc{Kind: Func, Type: hook})
	b.Import(host, "again", Desc{Kind: Func, Type: hook})
	b.Import(from, HiddenName(int(s.Entry)), Desc{Kind: Global, Elem: I32, Mutable: true})
	for i, d := range m.Tables {
		b.Import(from, HiddenName(i), d)
	}
	b.Import(from, HiddenName(int(s.Table)), Desc{Kind: Table, Elem: FuncRef, Limits: Limits{Min: m.slots()}})
	for i, d := range m.Memories {
		b.Import(from, HiddenName(i), d)
	}
	for i, d := range m.Tags {
		b.Import(from, HiddenName(i), d)
	}
	// Globals and functions that the function uses; the copy's own globals come after them.
	at, sites := w.at, 0
	refs := map[uint32]bool{}
	fun := func(i uint32) {
		if _, ok := w.funcs[i]; !ok && int(i) < len(m.Funcs)+len(s.helpers) {
			d := Desc{Kind: Func}
			if int(i) < len(m.Funcs) {
				d.Type = m.Funcs[i].Type
			}
			for k, n := range s.helpers {
				if n == i {
					d.Type = b.Type(helperType(k[0]))
				}
			}
			w.funcs[i] = b.Import(from, HiddenName(int(i)), d)
		}
	}
	for !w.bad && w.at < len(w.b_()) {
		op := w.op()
		from2 := w.at
		w.skip(op)
		args := w.b_()[from2:w.at]
		n, _ := binary.Uvarint(args)
		switch op {
		case 0x23, 0x24:
			if _, ok := w.globals[uint32(n)]; !ok && n < uint64(len(m.Globals)) {
				w.globals[uint32(n)] = b.Import(from, HiddenName(int(n)), m.Globals[n])
			}
		case 0x10, 0x12:
			fun(uint32(n))
		case 0xd2:
			fun(uint32(n))
			if f := uint32(n); !refs[f] && int(f) < len(m.Funcs) {
				refs[f] = true
				b.Declare(w.funcs[f])
				w.c.Refs = append(w.c.Refs, f)
			}
		default:
			if k, ok := segment(op, args); ok {
				fun(s.helpers[k])
			}
		}
		sites++
	}
	if w.bad {
		return nil, errStops
	}
	w.reader.at = at
	number := func() int {
		return int(b.Define(Desc{Kind: Global, Elem: I32, Mutable: true}, []byte{0x41, 0}))
	}
	c := w.c
	c.Active, c.Saved, c.Traps = number(), number(), number()
	c.Bits = b.counts[Global]
	for range sites/32 + 1 {
		number()
	}
	for _, t := range w.locals[:w.mine] {
		c.Locals = append(c.Locals, w.keep(t))
	}
	if err := w.body(s, t); err != nil {
		return nil, err
	}

	decl := binary.AppendUvarint(nil, uint64(len(w.locals)-w.params))
	for _, t := range w.locals[w.params:] {
		decl = append(append(decl, 1), t...)
	}
	own := b.define(m.Funcs[fn].Type, decl, w.out)
	b.Declare(own)
	// The table gets it when the module starts.
	b.active = append(b.active, ops([]byte{2}, binary.AppendUvarint(nil, uint64(s.Table)), i32Const(uint32(i+1)), []byte{0x0b, 0, 1}, binary.AppendUvarint(nil, uint64(own))))
	for _, f := range c.Refs {
		b.Export(RefName(int(f)), Global, b.Define(Desc{Kind: Global, Elem: FuncRef}, Op(0xd2, w.funcs[f])))
	}
	c.Bin = b.Bytes(name)
	return c, nil
}

func (w *copier) b_() []byte { return w.reader.b }

func (w *copier) local(t ValType) uint32 {
	w.locals = append(w.locals, t)
	return uint32(len(w.locals) - 1)
}

// keep makes a global for a value of type t.
func (w *copier) keep(t ValType) Value {
	var init []byte
	switch t {
	case I32, I64:
		init = []byte{0x41 + byte(I32[0]-t[0]), 0}
	case F32:
		init = []byte{0x43, 0, 0, 0, 0}
	case F64:
		init = []byte{0x44, 0, 0, 0, 0, 0, 0, 0, 0}
	case V128:
		init = append([]byte{0xfd, 0x0c}, make([]byte, 16)...)
	case FuncRef, ExternRef:
		init = []byte{0xd0, t[0]}
	default:
		return Value{t, -1}
	}
	w.c.Kept = append(w.c.Kept, int(w.b.Define(Desc{Kind: Global, Elem: t, Mutable: true}, init)))
	return Value{t, w.c.Kept[len(w.c.Kept)-1]}
}

func (w *copier) put(l ...[]byte) {
	for _, b := range l {
		w.out = append(w.out, b...)
	}
}

func (w *copier) push(l ...ValType) { w.stack = append(w.stack, l...) }

// pop takes n values away, or as many as the block has if the code can't be reached.
func (w *copier) pop(n int) (l []ValType, err error) {
	at := len(w.stack) - n
	if at < w.blocks[len(w.blocks)-1].height {
		return nil, errStops
	}
	l = w.stack[at:]
	w.stack = w.stack[:at:at]
	w.clean = min(w.clean, at)
	return l, nil
}

// mirror has all of the stack in locals as well.
func (w *copier) mirror() error {
	at := func(i int) (uint32, error) {
		t := w.stack[i]
		if t != I32 && t != I64 && t != F32 && t != F64 && t != V128 && t != FuncRef && t != ExternRef && t != ExnRef {
			return 0, errStops
		}
		k := mirror{i, t}
		n, ok := w.mirrors[k]
		if !ok {
			n = int(w.local(t))
			w.mirrors[k] = n
			w.c.Locals = append(w.c.Locals, w.keep(t)) // cut off at the end
		}
		return uint32(n), nil
	}
	for i := len(w.stack) - 1; i >= w.clean; i-- {
		n, err := at(i)
		if err != nil {
			return err
		}
		w.put(Op(0x21, n))
	}
	for i := w.clean; i < len(w.stack); i++ {
		n, _ := at(i)
		w.put(Op(0x20, n))
	}
	w.clean = len(w.stack)
	return nil
}

// kept is the Value of a local: after the function's own, there is none for my and hit.
func (w *copier) kept(local int) Value {
	if local > w.mine {
		local -= 2
	}
	return w.c.Locals[local]
}

// save puts the function's values into the globals, but for the last drop of the stack.
func (w *copier) save(at, drop int, to map[int][]Value) {
	for i := range w.mine {
		if v := w.kept(i); v.Global >= 0 {
			w.put(Op(0x20, uint32(i)), Op(0x24, uint32(v.Global)))
		}
	}
	l := make([]Value, 0, len(w.stack))
	for i, t := range w.stack[:len(w.stack)-drop] {
		n := w.mirrors[mirror{i, t}]
		v := w.kept(n)
		if l = append(l, v); v.Global >= 0 {
			w.put(Op(0x20, uint32(n)), Op(0x24, uint32(v.Global)))
		}
	}
	to[at] = l
	w.put(Op(0x20, w.my), Op(0x24, uint32(w.c.Saved)), Op(0x20, w.my), Op(0x24, uint32(w.c.Active)))
}

// site is where the function can stop.
func (w *copier) site(at int, op uint32) {
	k, traps := len(w.c.Sites), traps(op)
	w.c.Sites = append(w.c.Sites, at)
	w.put(Op(0x23, uint32(w.c.Bits+k/32)), i32Const(1<<(k%32)), []byte{0x71})
	if k == 0 {
		w.put(Op(0x23, 0), []byte{0x72})
	}
	if traps {
		w.put(Op(0x22, w.hit), Op(0x23, uint32(w.c.Traps)), []byte{0x72})
	}
	w.put([]byte{0x04, 0x40})
	w.save(at, 0, w.c.stack)
	if traps {
		w.put(Op(0x20, w.hit), []byte{0x04, 0x40})
	}
	w.put(i32Const(w.id), i32Const(uint32(k)), Op(0x10, 0), []byte{0x0b})
	if traps {
		w.put([]byte{0x0b})
	}
}

// traps reports whether an instruction can end what runs, by an exception too.
func traps(op uint32) bool {
	switch {
	case op == 0x00, op == 0x08, op == 0x0a, op == 0x11, op == 0x13, op == 0x25, op == 0x26, op >= 0x28 && op <= 0x3e,
		op >= 0x6d && op <= 0x70, op >= 0x7f && op <= 0x82, op >= 0xa8 && op <= 0xab, op >= 0xae && op <= 0xb1,
		op >= 0xfc08 && op <= 0xfc0e, op == 0xfc11, op >= 0xfd00 && op <= 0xfd0b, op >= 0xfd54 && op <= 0xfd5d,
		op >= 0xfe00 && op != 0xfe03 && op < 0xff00:
		return true
	}
	return false
}

// leave is for before a function returns.
func (w *copier) leave() {
	w.put(Op(0x20, w.my), []byte{0x41, 1, 0x6b}, Op(0x24, uint32(w.c.Active)))
}

func (w *copier) blockType(r *reader) (t FuncType) {
	if r.at < len(r.b) && r.b[r.at] >= 0x40 && r.b[r.at] < 0x80 {
		if r.b[r.at] != 0x40 {
			t.Results = []ValType{r.valType()}
		}
		return t
	}
	if i := r.int(); i >= 0 && i < int64(len(w.m.Types)) {
		return w.m.Types[i]
	}
	r.bad = true
	return t
}

func (w *copier) body(s *Stops, t FuncType) error {
	w.locals = w.locals[:w.mine+2]
	if !w.plain {
		active := uint32(w.c.Active)
		w.put(Op(0x23, active), []byte{0x41, 1, 0x6a}, Op(0x22, w.my), Op(0x24, active),
			Op(0x20, w.my), []byte{0x41, 1, 0x4a, 0x04, 0x40}, i32Const(w.id), Op(0x20, w.my), Op(0x10, 1), []byte{0x0b})
	}
	// The function's own label is that of a block, after which it says that it has left.
	switch len(t.Results) {
	case 0:
		w.put([]byte{0x02, 0x40})
	case 1:
		w.put([]byte{0x02}, []byte(t.Results[0]))
	default:
		w.put(signed(0x02, int64(w.b.Type(FuncType{Results: t.Results}))))
	}
	w.blocks = []block{{results: t.Results}}
	for len(w.blocks) > 0 {
		at := w.at
		op := w.op()
		args := w.at
		w.skip(op)
		if w.bad {
			return errStops
		}
		w.c.places = append(w.c.places, [2]int{len(w.out), at})
		if err := w.instruction(s, op, at, w.b_()[at:args], w.b_()[args:w.at]); err != nil {
			return err
		}
	}
	if !w.plain {
		w.leave()
	}
	w.c.Locals = w.c.Locals[:w.mine]
	if len(w.c.Sites) == 0 {
		w.c.Sites = []int{w.c.places[0][1]}
	}
	return nil
}

func signed(op byte, v int64) []byte { return append([]byte{op}, i32Const(uint32(v))[1:]...) }

func (w *copier) instruction(s *Stops, op uint32, at int, raw, args []byte) error {
	r := &reader{b: args}
	top := &w.blocks[len(w.blocks)-1]
	see := !w.plain && !top.dead
	if see {
		if err := w.mirror(); err != nil {
			return err
		}
		if op != 0x02 && op != 0x03 && op != 0x05 && op != 0x06 && op != 0x07 {
			w.site(at, op)
		}
	}
	same := func() { w.put(raw, args) }
	dead := func() {
		w.stack = w.stack[:top.height:top.height]
		w.clean = min(w.clean, top.height)
		top.dead = true
	}
	index := func(m map[uint32]uint32) {
		w.put(raw, binary.AppendUvarint(nil, uint64(m[uint32(r.uint())])))
	}
	call := func(t FuncType, more int, write func()) error {
		if !see {
			write()
			return nil
		}
		if len(t.Params)+more > len(w.stack) {
			return errStops
		}
		w.save(at, len(t.Params)+more, w.c.under)
		write()
		if _, err := w.pop(len(t.Params) + more); err != nil {
			return err
		}
		w.push(t.Results...)
		return nil
	}
	typed := func(n uint64) (FuncType, error) {
		if n >= uint64(len(w.m.Types)) {
			return FuncType{}, errStops
		}
		return w.m.Types[n], nil
	}
	callee := func() (FuncType, error) {
		n, _ := binary.Uvarint(args)
		if n >= uint64(len(w.m.Funcs)) {
			return FuncType{}, errStops
		}
		return w.m.Types[w.m.Funcs[n].Type], nil
	}
	switch op {
	case 0x02, 0x03, 0x04, 0x06, 0x1f:
		same()
		b := block{op: op, dead: top.dead, unseen: top.dead}
		t := w.blockType(r)
		if r.bad {
			return errStops
		}
		if b.params, b.results = t.Params, t.Results; see {
			if op == 0x04 {
				if _, err := w.pop(1); err != nil {
					return err
				}
			}
			if _, err := w.pop(len(t.Params)); err != nil {
				return err
			}
		}
		b.height = len(w.stack)
		w.blocks = append(w.blocks, b)
		if see {
			w.push(t.Params...)
			w.clean = b.height
		}
		return nil
	case 0x05:
		same()
		w.stack, w.clean = append(w.stack[:top.height:top.height], top.params...), min(w.clean, top.height)
		top.dead = top.unseen
		return nil
	case 0x0b:
		same()
		b := *top
		if w.blocks = w.blocks[:len(w.blocks)-1]; len(w.blocks) > 0 {
			w.stack, w.clean = w.stack[:b.height:b.height], min(w.clean, b.height)
			if !b.unseen {
				w.push(b.results...)
			}
		}
		return nil
	case 0x0f:
		if w.plain {
			same()
			return nil
		}
		w.put(Op(0x0c, uint32(len(w.blocks)-1)))
		dead()
		return nil
	case 0x10, 0x12:
		t, err := callee()
		if err != nil {
			return err
		}
		if op == 0x12 {
			if !w.plain {
				w.leave()
			}
			index(w.funcs)
			dead()
			return nil
		}
		return call(t, 0, func() { index(w.funcs) })
	case 0x11, 0x13:
		t, err := typed(r.uint())
		if err != nil {
			return err
		}
		if op == 0x13 {
			if !w.plain {
				w.leave()
			}
			same()
			dead()
			return nil
		}
		return call(t, 1, same)
	case 0x23, 0x24:
		n, _ := binary.Uvarint(args)
		index(w.globals)
		if !see {
			return nil
		}
		if n >= uint64(len(w.m.Globals)) {
			return errStops
		}
		if op == 0x23 {
			w.push(w.m.Globals[n].Elem)
			return nil
		}
		_, err := w.pop(1)
		return err
	case 0xd2:
		index(w.funcs)
		if see {
			w.push(FuncRef)
		}
		return nil
	case 0xfc08, 0xfc09, 0xfc0c, 0xfc0d:
		k, _ := segment(op, args)
		w.put(Op(0x10, w.funcs[s.helpers[k]]))
		if see && (op == 0xfc08 || op == 0xfc0c) {
			_, err := w.pop(3)
			return err
		}
		return nil
	}
	same()
	if !see {
		return nil
	}
	switch op {
	case 0x00, 0x08, 0x0a, 0x0c, 0x0e: // unreachable throw throw_ref br br_table
		dead()
		return nil
	case 0x1b, 0x1c:
		l, err := w.pop(3)
		if err != nil {
			return err
		}
		t := l[0]
		if op == 0x1c {
			r.count()
			t = r.valType()
		}
		w.push(t)
		return nil
	case 0x20, 0x21, 0x22:
		n := r.uint()
		if n >= uint64(w.mine) {
			return errStops
		}
		if op != 0x20 {
			if _, err := w.pop(1); err != nil {
				return err
			}
		}
		if op != 0x21 {
			w.push(w.locals[n])
		}
		return nil
	case 0x25, 0x26, 0xfc0f:
		n := r.uint()
		if n >= uint64(len(w.m.Tables)) {
			return errStops
		}
		if _, err := w.pop(map[uint32]int{0x25: 1, 0x26: 2, 0xfc0f: 2}[op]); err != nil {
			return err
		}
		if op == 0x25 {
			w.push(w.m.Tables[n].Elem)
		} else if op == 0xfc0f {
			w.push(I32)
		}
		return nil
	case 0xd0:
		if len(args) != 1 {
			return errStops
		}
		w.push(ValType(args))
		return nil
	}
	n, result, ok := effect(op)
	if !ok {
		return errStops
	}
	if _, err := w.pop(n); err != nil {
		return err
	}
	if result != "" {
		w.push(result)
	}
	return nil
}

// effect is how many values an instruction takes from the stack, and what it puts there.
func effect(op uint32) (n int, result ValType, ok bool) {
	name := opNames[op]
	kind, what, _ := strings.Cut(name, ".")
	types := map[string]ValType{"i32": I32, "i64": I64, "f32": F32, "f64": F64}
	t, plain := types[kind]
	switch {
	case op == 0x01 || op == 0xfe03 || op == 0xd1:
		if op == 0xd1 {
			return 1, I32, true
		}
		return 0, "", true
	case op == 0x0d || op == 0x1a:
		return 1, "", true
	case op == 0x3f || op == 0xfc10:
		return 0, I32, true
	case op == 0x40:
		return 1, I32, true
	case op == 0xfc0a || op == 0xfc0b || op == 0xfc0e || op == 0xfc11:
		return 3, "", true
	case op == 0xfe00:
		return 2, I32, true
	case op == 0xfe01 || op == 0xfe02:
		return 3, I32, true
	case op >= 0xfe10 && op <= 0xfe4e && plain:
		switch {
		case strings.Contains(what, "load"):
			return 1, t, true
		case strings.Contains(what, "store"):
			return 2, "", true
		case strings.Contains(what, "cmpxchg"):
			return 3, t, true
		}
		return 2, t, true
	case op >= 0x28 && op <= 0x35:
		return 1, t, true
	case op >= 0x36 && op <= 0x3e:
		return 2, "", true
	case op >= 0x41 && op <= 0x44:
		return 0, t, true
	case op == 0x45 || op == 0x50:
		return 1, I32, true
	case op >= 0x46 && op <= 0x66:
		return 2, I32, true
	case op >= 0x67 && op <= 0xc4 || op >= 0xfc00 && op <= 0xfc07:
		switch {
		case op <= 0x69, op >= 0x79 && op <= 0x7b, op >= 0x8b && op <= 0x91, op >= 0x99 && op <= 0x9f, op >= 0xa7:
			return 1, t, true
		}
		return 2, t, true
	case op >= 0xfd00 && op <= 0xfdff || op >= 0xfd100 && op <= 0xfd113:
		return effect128(kind, what)
	}
	return 0, "", false
}

func effect128(kind, what string) (n int, result ValType, ok bool) {
	has := func(l ...string) bool {
		return slices.ContainsFunc(l, func(s string) bool { return strings.HasPrefix(what, s) })
	}
	switch {
	case what == "":
		return 0, "", false
	case what == "const":
		return 0, V128, true
	case has("load") && strings.HasSuffix(what, "_lane"):
		return 2, V128, true
	case has("load"):
		return 1, V128, true
	case has("store"):
		return 2, "", true
	case has("extract_lane"):
		return 1, map[string]ValType{"i64x2": I64, "f32x4": F32, "f64x2": F64}[kind] + map[bool]ValType{true: I32}[kind[0] == 'i' && kind != "i64x2"], true
	case has("any_true", "all_true", "bitmask"):
		return 1, I32, true
	case has("bitselect", "qfm", "relaxed_laneselect", "dot_i8x16_i7x16_add"):
		return 3, V128, true
	case has("splat", "abs", "neg", "sqrt", "ceil", "floor", "trunc", "nearest", "popcnt", "extend_", "extadd_", "convert_", "demote", "promote", "relaxed_trunc") || what == "not":
		return 1, V128, true
	}
	return 2, V128, true // also replace_lane and shifts
}

// RelinkStops is Relink for a module whose functions can stop. A module without any has no Stops.
func (m *Module) RelinkStops(from, name string) ([]byte, *Stops) {
	if len(m.Funcs) == m.Imported(Func) {
		return m.Relink(from, name), nil
	}
	s, helpers, code := m.stops()
	return m.relink(from, name, s, helpers, code), s
}

// Engine is a module that has the engine's function "enter" at the start of the table of
// copies: it is given id, and the number of a function.
func (m *Module) Engine(s *Stops, from, host, name string, id uint32) []byte {
	b := &Builder{}
	enter := b.Import(host, "enter", Desc{Kind: Func, Type: b.Type(FuncType{Params: []ValType{I32, I32}})})
	b.Import(from, HiddenName(int(s.Table)), Desc{Kind: Table, Elem: FuncRef, Limits: Limits{Min: m.slots()}})
	own := b.Func(b.Type(FuncType{Params: []ValType{I32}}), ops(i32Const(id), Op(0x20, 0), Op(0x10, enter)))
	b.active = append(b.active, ops([]byte{0}, i32Const(0), []byte{0x0b, 1}, binary.AppendUvarint(nil, uint64(own))))
	return b.Bytes(name)
}
