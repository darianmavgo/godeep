package wasmbin

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"godeep/pkg/web/v8/value"
)

// Info is what the developer tools show of a binary (V8's module decoder, names provider
// and disassembler). All offsets are in the binary.
type Info struct {
	Raw      []byte
	Name     string
	Code     int // where the code section begins, 0 for none
	BuildID  []byte
	Map      string // the source map's address
	Dwarf    bool   // it has debug information itself
	External string // or this file has
	Bodies   []Body // of the functions that aren't imported

	m         *Module
	items     [12][]int // where the items of each section begin
	elems     []elem
	data      []data
	inits     [][2]int // of the globals that aren't imported
	start     int
	funcNames map[uint32]string
	names     [12]map[uint32]string
	inner     [12]map[uint32]map[uint32]string
	made      [5]map[uint32]string // from imports and exports
}

// Body is where a function's code is, from its locals on.
type Body struct{ From, To int }

type elem struct {
	mode   byte // 0 active, 1 passive, 2 declarative
	table  uint32
	offset [2]int
	typ    ValType
	funcs  []uint32
	exprs  [][2]int
}

type data struct {
	active bool
	memory uint32
	offset [2]int
	bytes  [2]int
}

// Subsections of the names.
const (
	nameModule = iota
	nameFunc
	nameLocal
	nameLabel
	nameType
	nameTable
	nameMemory
	nameGlobal
	nameElem
	nameData
	nameField
	nameTag
)

// Inspect reads m's binary once more for the tools.
func (m *Module) Inspect() *Info {
	m.once.Do(func() { m.info = m.inspect() })
	return m.info
}

func (m *Module) inspect() *Info {
	x := &Info{Raw: m.Raw, m: m, start: -1}
	for at := 8; at < len(m.Raw); {
		id := m.Raw[at]
		size, n := binary.Uvarint(m.Raw[at+1:])
		from := at + 1 + max(n, 0)
		if n <= 0 || size > uint64(len(m.Raw)-from) {
			break
		}
		at = from + int(size)
		x.section(id, &reader{b: m.Raw[:at], at: from})
	}
	for i := range x.made {
		x.made[i] = map[uint32]string{}
	}
	var next [5]uint32
	for _, im := range m.Imports {
		x.made[im.Kind][next[im.Kind]] = "$" + ident(im.Module) + "." + ident(im.Name)
		next[im.Kind]++
	}
	for _, e := range m.Exports {
		if _, ok := x.made[e.Kind][e.Index]; !ok && e.Name != "" {
			x.made[e.Kind][e.Index] = "$" + ident(e.Name)
		}
	}
	return x
}

func (x *Info) section(id byte, r *reader) {
	each := func(item func()) {
		for range r.count() {
			if r.bad {
				return
			}
			if int(id) < len(x.items) {
				x.items[id] = append(x.items[id], r.at)
			}
			item()
		}
	}
	expr := func() [2]int {
		from := r.at
		r.skipExpr()
		return [2]int{from, r.at}
	}
	bytes := func() [2]int {
		n := r.count()
		r.at += n
		return [2]int{r.at - n, r.at}
	}
	switch id {
	case 0:
		switch r.name() {
		case "name":
			x.readNames(r)
		case "sourceMappingURL":
			if s := r.name(); !r.bad && x.Map == "" {
				x.Map = s
			}
		case ".debug_info":
			x.Dwarf = true
		case "external_debug_info":
			if s := r.name(); !r.bad {
				x.External = s
			}
		case "build_id":
			if b := bytes(); !r.bad {
				x.BuildID = x.Raw[b[0]:b[1]]
			}
		}
	case 2:
		each(func() {
			r.name()
			r.name()
			switch Kind(r.byte()) {
			case Func:
				r.uint()
			case Table:
				r.table()
			case Memory:
				r.limits()
			case Global:
				r.global()
			default:
				r.byte()
				r.uint()
			}
		})
	case 4:
		each(func() { r.table() })
	case 5:
		each(func() { r.limits() })
	case 6:
		each(func() {
			r.global()
			x.inits = append(x.inits, expr())
		})
	case 8:
		x.items[8] = []int{r.at}
		x.start = int(r.uint())
	case 9:
		each(func() {
			f := r.uint()
			e := elem{typ: "\x64\x70"}
			if f&1 != 0 {
				e.mode = 1 + byte(f>>1&1)
			} else {
				if f&2 != 0 {
					e.table = uint32(r.uint())
				}
				e.offset = expr()
			}
			if f&3 != 0 {
				if f&4 != 0 {
					e.typ = r.valType()
				} else {
					r.byte()
				}
			} else if f&4 != 0 {
				e.typ = FuncRef
			}
			for range r.count() {
				if f&4 != 0 {
					e.exprs = append(e.exprs, expr())
				} else {
					e.funcs = append(e.funcs, uint32(r.uint()))
				}
			}
			x.elems = append(x.elems, e)
		})
	case 10:
		x.Code = r.at
		each(func() {
			b := bytes()
			x.Bodies = append(x.Bodies, Body{b[0], b[1]})
		})
	case 11:
		each(func() {
			f := r.uint()
			d := data{active: f != 1}
			if f == 2 {
				d.memory = uint32(r.uint())
			}
			if d.active {
				d.offset = expr()
			}
			d.bytes = bytes()
			x.data = append(x.data, d)
		})
	case 13:
		for range r.count() {
			x.items[0] = append(x.items[0], r.at)
			r.byte()
			r.uint()
		}
	}
}

func (x *Info) readNames(r *reader) {
	all := func(empty bool) map[uint32]string {
		l := map[uint32]string{}
		for range r.count() {
			i, n := uint32(r.uint()), r.count()
			if r.bad {
				break
			}
			s := x.Raw[r.at : r.at+n]
			r.at += n
			if utf8.Valid(s) && (n > 0 || empty) {
				l[i] = string(s)
			}
		}
		return l
	}
	for !r.bad && r.at < len(r.b) {
		id, n := r.byte(), r.count()
		if r.bad || id&0x80 != 0 {
			return
		}
		end := r.at + n
		switch {
		case id == nameModule:
			if s := r.name(); !r.bad && x.Name == "" {
				x.Name = s
			}
		case id == nameFunc:
			if x.funcNames == nil {
				x.funcNames = all(true)
			}
		case id == nameLocal || id == nameLabel || id == nameField:
			if x.inner[id] != nil {
				break
			}
			x.inner[id] = map[uint32]map[uint32]string{}
			for range r.count() {
				i := uint32(r.uint())
				if x.inner[id][i] = all(false); r.bad {
					break
				}
			}
		case int(id) < len(x.names) && x.names[id] == nil:
			x.names[id] = all(false)
		}
		r.at = end
	}
}

// ident is s with a _ for each character that a name in the text can't have.
func ident(s string) string {
	var b strings.Builder
	for _, c := range s {
		switch {
		case c > ' ' && c < 0x7f && !strings.ContainsRune("\"(),;[]{}", c):
			b.WriteRune(c)
		case c > 0xffff:
			b.WriteString("__")
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// named is the name of number i of a kind in the text, with its number as a comment if noted
// and the module has a name for it.
func named(own map[uint32]string, made map[uint32]string, other string, i uint32, noted bool) string {
	s, ok := own[i]
	if ok {
		s = "$" + s
	} else if s, ok = made[i]; !ok {
		return other + strconv.Itoa(int(i))
	}
	if noted {
		s += fmt.Sprintf(" (;%d;)", i)
	}
	return s
}

// Func is how the text calls function i.
func (x *Info) Func(i uint32) string { return x.fn(i, false) }

// FuncName is function i's own name.
func (x *Info) FuncName(i uint32) (string, bool) { s, ok := x.funcNames[i]; return s, ok }

func (x *Info) fn(i uint32, noted bool) string {
	return named(x.funcNames, x.made[Func], "$func", i, noted)
}
func (x *Info) table(i uint32, noted bool) string {
	return named(x.names[nameTable], x.made[Table], "$table", i, noted)
}

// Memory is how the text calls memory i.
func (x *Info) Memory(i uint32) string { return x.memory(i, false) }
func (x *Info) memory(i uint32, noted bool) string {
	return named(x.names[nameMemory], x.made[Memory], "$memory", i, noted)
}

// Global is how the text calls global i.
func (x *Info) Global(i uint32) string { return x.global(i, false) }
func (x *Info) global(i uint32, noted bool) string {
	return named(x.names[nameGlobal], x.made[Global], "$global", i, noted)
}

// Table is how the text calls table i.
func (x *Info) Table(i uint32) string { return x.table(i, false) }
func (x *Info) tag(i uint32, noted bool) string {
	return named(x.names[nameTag], x.made[Tag], "$tag", i, noted)
}
func (x *Info) elem(i uint32, noted bool) string {
	return named(x.names[nameElem], nil, "$elem", i, noted)
}

// Local is how the text calls local i of function f.
func (x *Info) Local(f, i uint32) string { return x.local(f, i, false) }
func (x *Info) local(f, i uint32, noted bool) string {
	return named(x.inner[nameLocal][f], nil, "$var", i, noted)
}

var heapTypes = map[byte]string{0x74: "noexn", 0x73: "nofunc", 0x72: "noextern", 0x71: "none", 0x70: "func", 0x6f: "extern",
	0x6e: "any", 0x6d: "eq", 0x6c: "i31", 0x6b: "struct", 0x6a: "array", 0x69: "exn"}

func (x *Info) heap(t string) string {
	if len(t) == 1 && heapTypes[t[0]] != "" {
		return heapTypes[t[0]]
	}
	i, _ := varint([]byte(t))
	return named(x.names[nameType], nil, "$type", uint32(i), false)
}

// Type is how the text writes t.
func (x *Info) Type(t ValType) string {
	switch {
	case t == "":
		return "<invalid>"
	case t[0] == 0x64:
		return "(ref " + x.heap(string(t[1:])) + ")"
	case t[0] == 0x63:
		if len(t) == 2 && heapTypes[t[1]] != "" {
			return x.Type(t[1:])
		}
		return "(ref null " + x.heap(string(t[1:])) + ")"
	case t.IsRef():
		switch s := heapTypes[t[0]]; s {
		case "none":
			return "nullref"
		case "nofunc", "noextern", "noexn":
			return "null" + s[2:] + "ref"
		default:
			return s + "ref"
		}
	}
	return t.String()
}

// varint reads a signed LEB128 number.
func varint(b []byte) (v int64, n int) {
	for shift := 0; n < len(b) && shift < 70; shift += 7 {
		c := b[n]
		n++
		if shift < 64 {
			v |= int64(c&0x7f) << shift
		}
		if c&0x80 == 0 {
			if shift+7 < 64 && c&0x40 != 0 {
				v |= -1 << (shift + 7)
			}
			return v, n
		}
	}
	return 0, 0
}

func (r *reader) int() int64 {
	v, n := varint(r.b[min(r.at, len(r.b)):])
	r.bad = r.bad || n == 0
	r.at += n
	return v
}

// Text is a module as text.
type Text struct {
	Lines  []string
	At     []int // the place of each line
	Bodies []int // of each function that isn't imported where its first instruction and its end are
}

// The most text that is made (--wasm-disassembly-max-mb).
const maxText = 1000 << 20

type writer struct {
	*Info
	t     *Text
	line  []byte
	place int // of the line that is being written
	size  int
}

func (w *writer) put(s ...string) {
	for _, s := range s {
		w.line = append(w.line, s...)
	}
}

func (w *writer) next(at int) {
	w.t.Lines = append(w.t.Lines, string(w.line))
	w.t.At = append(w.t.At, w.place)
	w.size += len(w.line) + 1
	w.line, w.place = w.line[:0], at
}

// Text writes the module as V8 does.
func (x *Info) Text() *Text {
	w := &writer{Info: x, t: &Text{Bodies: []int{}}}
	w.put("(module")
	if x.Name != "" {
		w.put(" $", x.Name)
	}
	at := func(id, i int) int {
		if i < len(x.items[id]) {
			return x.items[id][i]
		}
		return 0
	}
	exported := func(k Kind, i uint32) {
		for _, e := range x.m.Exports {
			if e.Kind == k && e.Index == i {
				w.put(` (export "`, jsonText(e.Name), `")`)
			}
		}
	}
	var next [5]uint32
	item := func(d Desc, at int, im *Import) {
		k, i := d.Kind, next[d.Kind]
		next[k]++
		w.next(at)
		w.put("  (", [...]string{"func", "table", "memory", "global", "tag"}[k], " ")
		w.put([...]func(uint32, bool) string{x.fn, x.table, x.memory, x.global, x.tag}[k](i, true))
		from := func() {
			if im != nil {
				w.put(` (import "`, rawText([]byte(im.Module)), `" "`, rawText([]byte(im.Name)), `")`)
			}
		}
		if k == Tag {
			from()
		}
		if k == Memory && im != nil {
			exported(k, 0)
		} else {
			exported(k, i)
		}
		if k != Tag {
			from()
		}
		switch k {
		case Func:
			w.signature(x.m.Types[d.Type])
		case Table:
			w.put(" ", strconv.FormatUint(d.Limits.Min, 10), " ")
			if d.Limits.HasMax {
				w.put(strconv.FormatUint(d.Limits.Max, 10), " ")
			}
			w.put(x.Type(d.Elem))
		case Memory:
			w.put(" ", strconv.FormatUint(d.Limits.Min, 10))
			if d.Limits.HasMax {
				w.put(" ", strconv.FormatUint(d.Limits.Max, 10))
			}
			if d.Limits.Shared {
				w.put(" shared")
			}
		case Global:
			if d.Mutable {
				w.put(" (mut ", x.Type(d.Elem), ")")
			} else {
				w.put(" ", x.Type(d.Elem))
			}
			if n := int(i) - x.m.Imported(Global); n >= 0 && n < len(x.inits) {
				w.init(x.inits[n])
			}
		case Tag:
			for _, t := range x.m.Types[d.Type].Params {
				w.put(" (param ", x.Type(t), ")")
			}
		}
		w.put(")")
	}
	for i := range x.m.Imports {
		item(x.m.Imports[i].Desc, at(2, i), &x.m.Imports[i])
	}
	for _, k := range []struct {
		Kind
		at int
	}{{Table, 4}, {Memory, 5}, {Tag, 0}, {Global, 6}} {
		for i, d := range (*x.m.of(k.Kind))[next[k.Kind]:] {
			if d.Kind = k.Kind; k.Kind == Memory {
				i = len(x.items[5]) - 1 // V8 knows only the last one's place
			}
			item(d, at(k.at, i), nil)
		}
	}
	if x.start >= 0 {
		w.next(at(8, 0))
		w.put("  (start ", x.Func(uint32(x.start)), ")")
	}
	for i, e := range x.elems {
		w.next(at(9, i))
		w.put("  (elem ", x.elem(uint32(i), true))
		switch e.mode {
		case 0:
			if e.table != 0 {
				w.put(" (table ", x.Table(e.table), ")")
			}
			w.init(e.offset)
		case 2:
			w.put(" declare")
		}
		w.put(" ", x.Type(e.typ))
		for _, f := range e.funcs {
			w.put(" (ref.func ", x.Func(f), ")")
		}
		for _, p := range e.exprs {
			w.init(p)
		}
		w.put(")")
	}
	w.next(0)
	funcs := x.m.Funcs[next[Func]:]
	for i, b := range x.Bodies[:min(len(x.Bodies), len(funcs))] {
		n := next[Func] + uint32(i)
		w.place = b.From
		w.put("  (func ", x.fn(n, true))
		exported(Func, n)
		sig := x.m.Types[funcs[i].Type]
		for j, t := range sig.Params {
			w.put(" (param ", x.local(n, uint32(j), true), " ", x.Type(t), ")")
		}
		w.signature(FuncType{Results: sig.Results})
		w.next(b.From)
		w.t.Bodies = append(w.t.Bodies, w.body(n, len(sig.Params), b), b.To)
		if w.size > maxText {
			w.put("<truncated...>")
			w.next(0)
			return w.t
		}
	}
	for i, d := range x.data {
		w.place = at(11, i)
		w.put("  (data")
		if d.active {
			w.init(d.offset)
		}
		w.put(` "`, rawText(x.Raw[d.bytes[0]:d.bytes[1]]), `")`)
		w.next(0)
		if w.size > maxText {
			w.put("<truncated...>")
			w.next(0)
			return w.t
		}
	}
	w.place = len(x.Raw)
	w.put(")")
	w.next(0)
	return w.t
}

// signature writes the types of a function without its parameters' names.
func (w *writer) signature(t FuncType) {
	if len(t.Params) > 0 {
		w.put(" (param")
		for _, p := range t.Params {
			w.put(" ", w.Type(p))
		}
		w.put(")")
	}
	for _, r := range t.Results {
		w.put(" (result ", w.Type(r), ")")
	}
}

func (w *writer) init(p [2]int) {
	d := &code{writer: w, reader: reader{b: w.Raw[:p[1]], at: p[0]}}
	for d.at < p[1] && !d.bad {
		op := d.op()
		if op == 0x0b && d.at == p[1] {
			return
		}
		w.put(" (", opName(op))
		d.args(op)
		w.put(")")
	}
}

type label struct {
	n         uint32 // which block of the function it is
	line, col int
	name      string
}

// code writes instructions.
type code struct {
	*writer
	reader
	fn     uint32
	labels []label
	blocks uint32
	named  int
}

func (w *writer) body(n uint32, params int, b Body) (first int) {
	d := &code{writer: w, reader: reader{b: w.Raw[:b.To], at: b.From}, fn: n}
	d.locals(func(i int, t ValType) {
		w.put("    (local ", w.Local(n, uint32(params+i)), " ", w.Type(t), ")")
		w.next(b.From)
	})
	first = d.at
	w.place = first
	depth := 2
	for d.at < b.To && !d.bad {
		op := d.op()
		switch op {
		case 0x0b, 0x05, 0x07, 0x19, 0x18: // end else catch catch_all delegate
			if depth >= 1 {
				depth--
			}
		}
		for range depth {
			w.put("  ")
		}
		switch op {
		case 0x05, 0x07, 0x19, 0x02, 0x04, 0x03, 0x06, 0x1f:
			depth++
		}
		if op != 0x0b {
			w.put(opName(op))
		} else if depth < 1 {
			w.put(";; Unexpected end byte")
		} else if depth == 1 {
			w.put(")")
		} else {
			w.put("end")
			if i := len(d.labels) - 1; i >= 0 {
				if s := d.labels[i].name; s != "" {
					w.put(" ", s)
				}
				d.labels = d.labels[:i]
			}
		}
		switch op {
		case 0x02, 0x04, 0x03, 0x06, 0x1f:
			l := label{n: d.blocks, line: len(w.t.Lines), col: len(w.line)}
			d.blocks++
			d.args(op)
			d.labels = append(d.labels, l)
		default:
			d.args(op)
		}
		w.next(d.at)
	}
	return first
}

// locals reads the declarations of a body.
func (r *reader) locals(each func(i int, t ValType)) {
	i := 0
	for range r.count() {
		n, t := r.uint(), r.valType()
		if n > 50000 || r.bad {
			r.bad = true
			return
		}
		for range n {
			each(i, t)
			i++
		}
	}
}

// op reads an instruction's number: those after a prefix are 0xfd0c, 0xfd100 and so on.
func (r *reader) op() uint32 {
	c := uint32(r.byte())
	if c < 0xfb || c > 0xfe {
		return c
	}
	if n := uint32(r.uint()); n > 0xff {
		return c<<12 | n&0xfff
	} else {
		return c<<8 | n
	}
}

func opName(op uint32) string {
	if s := opNames[op]; s != "" {
		return s
	}
	return "invalid opcode"
}

// natural is the alignment that a load or a store has if none is said.
func natural(op uint32) uint64 {
	s := opNames[op]
	i := strings.Index(s, "load")
	if i < 0 {
		i = strings.Index(s, "store")
	}
	if i < 0 {
		i = strings.Index(s, "rmw")
	}
	if i < 0 { // memory.atomic.
		if strings.HasSuffix(s, "64") {
			return 3
		}
		return 2
	}
	n := strings.TrimLeft(s[i:], "adelmorstw_f")
	n = n[:len(n)-len(strings.TrimLeft(n, "0123456789x"))]
	if a, b, ok := strings.Cut(n, "x"); ok {
		u, _ := strconv.Atoi(a)
		v, _ := strconv.Atoi(b)
		n = strconv.Itoa(u * v)
	} else if n == "" {
		n = s[1:strings.IndexByte(s, '.')]
	}
	u, _ := strconv.Atoi(n)
	return uint64(bits.Len(uint(u))) - 4
}

func (d *code) label(depth uint64, op uint32) {
	i := uint64(len(d.labels)) - 1 - depth
	if op == 0x18 {
		i--
	}
	if i >= uint64(len(d.labels)) {
		d.put(" ", strconv.FormatUint(depth, 10))
		return
	}
	l := &d.labels[i]
	if l.name == "" {
		s, ok := d.inner[nameLabel][d.fn][l.n]
		if !ok {
			s = "label" + strconv.Itoa(d.named)
		}
		d.named++
		l.name = "$" + s
		line := d.t.Lines[l.line]
		d.t.Lines[l.line] = line[:l.col] + " " + l.name + line[l.col:]
	}
	d.put(" ", l.name)
}

// args reads and writes what comes after an instruction.
func (d *code) args(op uint32) {
	num := func() string { return strconv.FormatUint(d.uint(), 10) }
	index := func() uint32 { return uint32(d.uint()) }
	other := func(name func(uint32) string) { // number 0 isn't said
		if i := index(); i != 0 {
			d.put(" ", name(i))
		}
	}
	sig := func(i uint64) {
		if i < uint64(len(d.m.Types)) {
			d.signature(d.m.Types[i])
		} else {
			d.put(" (signature: ", strconv.FormatUint(i, 10), " INVALID)")
		}
	}
	block := func() {
		if d.at < len(d.b) && d.b[d.at] == 0x40 {
			d.at++
		} else if d.at < len(d.b) && d.b[d.at] > 0x40 && d.b[d.at] < 0x80 {
			d.signature(FuncType{Results: []ValType{d.valType()}})
		} else {
			sig(uint64(d.int()))
		}
	}
	memory := func() {
		align := d.uint()
		if align&0x40 != 0 {
			align &^= 0x40
			other(d.Memory)
		}
		order := align & 0x10
		if align &^= 0x10; order != 0 {
			if o := d.byte() & 15; o == 1 {
				d.put(" acqrel")
			} else if o != 0 {
				d.put(" INVALID(", strconv.Itoa(int(o)), ")")
			}
		}
		if off := d.uint(); off != 0 {
			d.put(" offset=", strconv.FormatUint(off, 10))
		}
		if align != natural(op) {
			d.put(" align=", strconv.FormatUint(1<<align, 10))
		}
	}
	switch {
	case op == 0x02 || op == 0x03 || op == 0x04 || op == 0x06:
		block()
	case op == 0x1f: // try_table
		block()
		for range d.count() {
			k := d.byte()
			d.put(" ", []string{"catch", "catch_ref", "catch_all", "catch_all_ref", "<invalid>"}[min(k, 4)])
			if k < 2 {
				d.put(" ", d.tag(index(), false))
			}
			d.label(d.uint(), op)
		}
	case op == 0x07 || op == 0x08: // catch throw
		d.put(" ", d.tag(index(), false))
	case op == 0x09 || op == 0x0c || op == 0x0d || op == 0x18 || op == 0xd5 || op == 0xd6:
		d.label(d.uint(), op)
	case op == 0x0e:
		for range d.count() + 1 {
			d.label(d.uint(), op)
		}
	case op == 0x10 || op == 0x12 || op == 0xd2:
		d.put(" ", d.Func(index()))
	case op == 0x11 || op == 0x13:
		sig(d.uint())
		other(d.Table)
	case op == 0x14 || op == 0x15:
		d.put(" ", named(d.names[nameType], nil, "$type", index(), false))
	case op == 0x1c:
		for range d.count() {
			d.put(" ", d.Type(d.valType()))
		}
	case op >= 0x20 && op <= 0x22:
		d.put(" ", d.Local(d.fn, index()))
	case op == 0x23 || op == 0x24:
		d.put(" ", d.Global(index()))
	case op == 0x25 || op == 0x26 || op == 0xfc0f || op == 0xfc10 || op == 0xfc11:
		d.put(" ", d.Table(index()))
	case op >= 0x28 && op <= 0x3e || op == 0xfc30 || op == 0xfc31 || op >= 0xfd00 && op <= 0xfd0b || op == 0xfd5c || op == 0xfd5d ||
		op >= 0xfe00 && op <= 0xfe02 || op >= 0xfe10 && op <= 0xfe4e:
		memory()
	case op >= 0xfd54 && op <= 0xfd5b:
		memory()
		d.put(" ", strconv.Itoa(int(d.byte())))
	case op == 0x3f || op == 0x40 || op == 0xfc0b:
		other(d.Memory)
	case op == 0x41 || op == 0x42:
		d.put(" ", strconv.FormatInt(d.int(), 10))
	case op == 0x43:
		if b := d.bytes(4); b != nil {
			d.put(" ", float32Text(binary.LittleEndian.Uint32(b)))
		}
	case op == 0x44:
		if b := d.bytes(8); b != nil {
			d.put(" ", float64Text(binary.LittleEndian.Uint64(b)))
		}
	case op == 0xd0:
		from := d.at
		d.int()
		d.put(" ", d.heap(string(d.b[from:min(d.at, len(d.b))])))
	case op == 0xfc08: // memory.init
		d.put(" ", num())
		if m := index(); m != 0 {
			d.put(" ", strconv.Itoa(int(m)))
		}
	case op == 0xfc09:
		d.put(" ", num())
	case op == 0xfc0a:
		if to, from := num(), num(); to != "0" || from != "0" {
			d.put(" ", to, " ", from)
		}
	case op == 0xfc0c: // table.init
		e := index()
		other(d.Table)
		d.put(" ", d.elem(e, false))
	case op == 0xfc0d:
		d.put(" ", d.elem(index(), false))
	case op == 0xfc0e:
		if to, from := index(), index(); to != 0 || from != 0 {
			d.put(" ", d.Table(to), " ", d.Table(from))
		}
	case op == 0xfd0c:
		d.put(" i32x4")
		if b := d.bytes(16); b != nil {
			for i := range 4 {
				d.put(fmt.Sprintf(" 0x%08X", binary.LittleEndian.Uint32(b[4*i:])))
			}
		}
	case op == 0xfd0d:
		for _, l := range d.bytes(16) {
			d.put(" ", strconv.Itoa(int(l)))
		}
	case op >= 0xfd15 && op <= 0xfd22 || strings.Contains(opNames[op], "_lane"):
		d.put(" ", strconv.Itoa(int(d.byte())))
	case op == 0xfe03:
		d.byte()
	}
}

func (r *reader) bytes(n int) []byte {
	if r.at+n > len(r.b) {
		r.bad = true
		return nil
	}
	r.at += n
	return r.b[r.at-n : r.at]
}

func float32Text(b uint32) string {
	f := math.Float32frombits(b)
	if s := special(float64(f), uint64(b&0x7fffff), 1<<22, b>>31 != 0); s != "" {
		return s
	}
	return strconv.FormatFloat(float64(f), 'g', 9, 64)
}

func float64Text(b uint64) string {
	f := math.Float64frombits(b)
	if s := special(f, b&(1<<52-1), 1<<51, b>>63 != 0); s != "" {
		return s
	}
	return value.NumberToString(f)
}

func special(f float64, payload, quiet uint64, neg bool) string {
	sign := ""
	if neg {
		sign = "-"
	}
	switch {
	case f == 0:
		return sign + "0.0"
	case math.IsInf(f, 0):
		return sign + "inf"
	case f == f:
		return ""
	case payload == quiet:
		return sign + "nan"
	case !neg:
		sign = "+"
	}
	return fmt.Sprintf("%snan:0x%x", sign, payload)
}

// rawText is a string in the text's own way.
func rawText(s []byte) string {
	b := make([]byte, 0, len(s))
	for _, c := range s {
		if c < 32 || c >= 127 || c == '"' || c == '\\' {
			b = append(b, '\\', "0123456789abcdef"[c>>4], "0123456789abcdef"[c&15])
		} else {
			b = append(b, c)
		}
	}
	return string(b)
}

// jsonText is an export's name.
func jsonText(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if i := strings.IndexByte("\b\t\n\f\r\"\\", c); i >= 0 {
			b.WriteString(`\` + `btnfr"\`[i:i+1])
		} else if c < 32 {
			fmt.Fprintf(&b, `\u%04x`, c)
		} else if c == 127 {
			b.WriteString(`\x7F`)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// Hash is V8's hash of the binary, which names a module without an address (rapidhash).
func (x *Info) Hash() uint32 {
	if len(x.Raw) > 16383 {
		return uint32(len(x.Raw))<<2 | 2
	}
	const s0, s1, s2 = 0x2d358dccaa6c78a5, 0x8bb84b93962eacc9, 0x4b33a62ed433d4a3
	mix := func(a, b uint64) uint64 { h, l := bits.Mul64(a, b); return h ^ l }
	le := binary.LittleEndian
	p, n := x.Raw, uint64(len(x.Raw))
	seed := mix(s0, s1) ^ n
	var a, b uint64
	if n <= 16 { // a module has 8 bytes at least
		a = uint64(le.Uint32(p))<<32 | uint64(le.Uint32(p[n-4:]))
		b = uint64(le.Uint32(p[4:]))<<32 | uint64(le.Uint32(p[n-8:]))
	} else {
		if len(p) > 48 {
			one, two := seed, seed
			for {
				seed = mix(le.Uint64(p)^s0, le.Uint64(p[8:])^seed)
				one = mix(le.Uint64(p[16:])^s1, le.Uint64(p[24:])^one)
				two = mix(le.Uint64(p[32:])^s2, le.Uint64(p[40:])^two)
				if p = p[48:]; len(p) < 48 {
					break
				}
			}
			seed ^= one ^ two
		}
		if len(p) > 16 {
			seed = mix(le.Uint64(p)^s2, le.Uint64(p[8:])^seed^s1)
			if len(p) > 32 {
				seed = mix(le.Uint64(p[16:])^s2, le.Uint64(p[24:])^seed)
			}
		}
		a, b = le.Uint64(x.Raw[n-16:]), le.Uint64(x.Raw[n-8:])
	}
	b, a = bits.Mul64(a^s1, b^seed)
	h := uint32(mix(a^s0^n, b^s1)) & (1<<30 - 1)
	if h == 0 {
		return 27
	}
	return h<<2 | 2
}

// First is where the first instruction of the function that Bodies has at i is, after its variables.
func (x *Info) First(i int) int {
	d := &reader{b: x.Raw[:x.Bodies[i].To], at: x.Bodies[i].From}
	d.locals(func(int, ValType) {})
	return d.at
}

// Breakable are the places in body i where a breakpoint can be, as V8 has them.
func (x *Info) Breakable(i int) (l []int) {
	b := x.Bodies[i]
	d := &code{writer: &writer{Info: x, t: &Text{}}, reader: reader{b: x.Raw[:b.To], at: b.From}}
	d.locals(func(int, ValType) {})
	for d.at < b.To && !d.bad {
		at := d.at // before op changes it
		op := d.op()
		if !slices.Contains([]uint32{0x02, 0x03, 0x05, 0x06, 0x07}, op) {
			l = append(l, at)
		}
		d.args(op)
		d.line = d.line[:0]
	}
	return l
}
