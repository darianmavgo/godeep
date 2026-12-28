// Package wasmbin reads as much of a WebAssembly binary as its JavaScript
// interface needs (imports, exports, types), and writes the small modules that
// the engine puts between a page's modules.
package wasmbin

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"sync"
	"unicode/utf8"
)

// ValType is a value type as it is in the binary: one byte, or more for a
// reference to a type of the module.
type ValType string

const (
	I32       ValType = "\x7f"
	I64       ValType = "\x7e"
	F32       ValType = "\x7d"
	F64       ValType = "\x7c"
	V128      ValType = "\x7b"
	FuncRef   ValType = "\x70"
	ExternRef ValType = "\x6f"
	ExnRef    ValType = "\x69"
)

// IsRef reports whether values of the type are references.
func (t ValType) IsRef() bool { return t != "" && t[0] <= 0x74 && t[0] >= 0x60 }

func (t ValType) String() string {
	switch t {
	case I32:
		return "i32"
	case I64:
		return "i64"
	case F32:
		return "f32"
	case F64:
		return "f64"
	case V128:
		return "v128"
	case FuncRef:
		return "funcref"
	case ExternRef:
		return "externref"
	case ExnRef:
		return "exnref"
	}
	return "ref"
}

// FuncType is a function's signature.
type FuncType struct{ Params, Results []ValType }

// Equal reports whether both are the same signature.
func (t FuncType) Equal(u FuncType) bool {
	return slices.Equal(t.Params, u.Params) && slices.Equal(t.Results, u.Results)
}

// Kind is what an import or export is.
type Kind byte

const (
	Func Kind = iota
	Table
	Memory
	Global
	Tag
)

func (k Kind) String() string {
	return [...]string{"function", "table", "memory", "global", "tag"}[k]
}

// Limits are those of a table or a memory.
type Limits struct {
	Min, Max uint64
	HasMax   bool
	Shared   bool
	Addr64   bool
}

// Desc describes a function, table, memory, global or tag.
type Desc struct {
	Kind    Kind
	Type    uint32  // of a function or tag
	Elem    ValType // of a table or a global
	Mutable bool
	Limits  Limits
}

type Import struct {
	Module, Name string
	Desc
}

type Export struct {
	Name  string
	Kind  Kind
	Index uint32
}

type Custom struct {
	Name string
	Data []byte
}

type section struct {
	id   byte
	body []byte
}

// Module is what was read of a binary.
type Module struct {
	Raw     []byte
	Types   []FuncType
	Imports []Import
	Exports []Export
	Customs []Custom
	// Funcs and so on describe all of a kind, the imported ones first.
	Funcs, Tables, Memories, Globals, Tags []Desc
	HasStart                               bool

	sections []section
	elems    bool
	once     sync.Once
	info     *Info
}

// Error is a fault at an offset of the binary, in V8's words.
type Error struct {
	Msg string
	At  int
}

func (e *Error) Error() string { return fmt.Sprintf("%s @+%d", e.Msg, e.At) }

// ErrUnknown means that the binary has something this package doesn't know.
var ErrUnknown = errors.New("unknown type in the module")

type reader struct {
	b   []byte
	at  int
	bad bool
}

func (r *reader) byte() byte {
	if r.at >= len(r.b) {
		r.bad = true
		return 0
	}
	r.at++
	return r.b[r.at-1]
}

func (r *reader) uint() uint64 {
	v, n := binary.Uvarint(r.b[min(r.at, len(r.b)):])
	if n <= 0 {
		r.bad = true
		return 0
	}
	r.at += n
	return v
}

// count is a length of a vector, whose items have a byte at least.
func (r *reader) count() int {
	n := r.uint()
	if n > uint64(len(r.b)-r.at) {
		r.bad = true
		return 0
	}
	return int(n)
}

func (r *reader) name() string {
	n := r.count()
	s := string(r.b[r.at : r.at+n])
	r.at += n
	r.bad = r.bad || !utf8.ValidString(s)
	return s
}

func (r *reader) valType() ValType {
	from := r.at
	if c := r.byte(); c == 0x63 || c == 0x64 {
		for r.byte()&0x80 != 0 && !r.bad {
		}
	}
	return ValType(r.b[from:min(r.at, len(r.b))])
}

func (r *reader) types() []ValType {
	l := make([]ValType, r.count())
	for i := range l {
		l[i] = r.valType()
	}
	return l
}

func (r *reader) limits() (l Limits) {
	f := r.byte()
	l.HasMax, l.Shared, l.Addr64 = f&1 != 0, f&2 != 0, f&4 != 0
	r.bad = r.bad || f > 7
	l.Min = r.uint()
	if l.HasMax {
		l.Max = r.uint()
	}
	return l
}

func (r *reader) table() Desc {
	t := r.valType()
	return Desc{Kind: Table, Elem: t, Limits: r.limits()}
}

func (r *reader) global() Desc {
	t := r.valType()
	return Desc{Kind: Global, Elem: t, Mutable: r.byte() == 1}
}

// skipExpr passes a constant expression.
func (r *reader) skipExpr() {
	for !r.bad {
		switch op := r.byte(); op {
		case 0x0b:
			return
		case 0x41, 0x42, 0x23, 0xd2, 0xd0: // i32.const i64.const global.get ref.func ref.null
			for r.byte()&0x80 != 0 && !r.bad {
			}
		case 0x43:
			r.at += 4
		case 0x44:
			r.at += 8
		case 0xfd: // v128.const
			r.uint()
			r.at += 16
		case 0x6a, 0x6b, 0x6c, 0x7c, 0x7d, 0x7e:
		default:
			r.bad = true
		}
	}
}

var sectionNames = []string{"Custom", "Type", "Import", "Function", "Table", "Memory", "Global", "Export", "Start", "Element", "Code", "Data", "DataCount", "Tag"}

// Parse reads a binary. An *Error is one that V8 has as well; after another
// error the binary may still be valid.
func Parse(raw []byte) (*Module, error) {
	word := func(at int, name, want string) error {
		if len(raw) < at+4 {
			return &Error{"expected 4 bytes, fell off end", len(raw)}
		}
		if string(raw[at:at+4]) != want {
			return &Error{fmt.Sprintf("expected %s % x, found % x", name, want, raw[at:at+4]), at}
		}
		return nil
	}
	if err := word(0, "magic word", "\x00asm"); err != nil {
		return nil, err
	}
	if err := word(4, "version", "\x01\x00\x00\x00"); err != nil {
		return nil, err
	}
	m := &Module{Raw: raw}
	last := -1
	for at := 8; at < len(raw); {
		id := raw[at]
		size, n := binary.Uvarint(raw[at+1:])
		if n <= 0 {
			return nil, &Error{"reached end while decoding section length", len(raw)}
		}
		if int(id) >= len(sectionNames) {
			return nil, &Error{fmt.Sprintf("unknown section code #0x%02x", id), at + 1 + n}
		}
		from := at + 1 + n
		if size > uint64(len(raw)-from) {
			return nil, &Error{fmt.Sprintf("section (code %d, \"%s\") extends past end of the module (length %d, remaining bytes %d)",
				id, sectionNames[id], size, len(raw)-from), at}
		}
		at = from + int(size)
		if id == 0 {
			n, l := binary.Uvarint(raw[from:at])
			switch {
			case l <= 0:
				return nil, &Error{"reached end while decoding length", at}
			case n > uint64(at-from-l):
				return nil, &Error{fmt.Sprintf("expected %d bytes, fell off end", n), from + l}
			}
		} else if p := place(id); p <= last {
			return nil, &Error{fmt.Sprintf("unexpected section <%s>", sectionNames[id]), from}
		} else {
			last = p
		}
		body := raw[from:at]
		if err := m.section(id, body); err != nil {
			return nil, err
		}
		if id != 0 {
			m.sections = append(m.sections, section{id, body})
		}
	}
	return m, nil
}

// place is where a section comes, which its number isn't.
func place(id byte) int { return slices.Index([]byte{1, 2, 3, 4, 5, 13, 6, 7, 8, 9, 12, 10, 11}, id) }

func (m *Module) section(id byte, body []byte) error {
	r := &reader{b: body}
	switch id {
	case 0:
		n := r.name()
		if !r.bad {
			m.Customs = append(m.Customs, Custom{n, body[r.at:]})
		}
		return nil
	case 1:
		for range r.count() {
			if r.byte() != 0x60 {
				return ErrUnknown
			}
			p := r.types()
			m.Types = append(m.Types, FuncType{p, r.types()})
		}
	case 2:
		for range r.count() {
			im := Import{Module: r.name(), Name: r.name()}
			k := Kind(r.byte())
			switch k {
			case Func:
				im.Desc = Desc{Kind: k, Type: uint32(r.uint())}
			case Table:
				im.Desc = r.table()
			case Memory:
				im.Desc = Desc{Kind: k, Limits: r.limits()}
			case Global:
				im.Desc = r.global()
			case Tag:
				r.byte()
				im.Desc = Desc{Kind: k, Type: uint32(r.uint())}
			default:
				return ErrUnknown
			}
			m.Imports = append(m.Imports, im)
			l := m.of(k)
			*l = append(*l, im.Desc)
		}
	case 3:
		for range r.count() {
			m.Funcs = append(m.Funcs, Desc{Type: uint32(r.uint())})
		}
	case 4:
		for range r.count() {
			if r.at < len(body) && body[r.at] == 0x40 { // with an initial value
				return ErrUnknown
			}
			m.Tables = append(m.Tables, r.table())
		}
	case 5:
		for range r.count() {
			m.Memories = append(m.Memories, Desc{Kind: Memory, Limits: r.limits()})
		}
	case 6:
		for range r.count() {
			m.Globals = append(m.Globals, r.global())
			r.skipExpr()
		}
	case 7:
		for range r.count() {
			e := Export{Name: r.name(), Kind: Kind(r.byte())}
			e.Index = uint32(r.uint())
			if e.Kind > Tag || int(e.Index) >= len(*m.of(e.Kind)) {
				return ErrUnknown
			}
			m.Exports = append(m.Exports, e)
		}
	case 8:
		m.HasStart = true
		return nil
	case 9:
		m.elems = true
		return nil
	case 13:
		for range r.count() {
			r.byte()
			m.Tags = append(m.Tags, Desc{Kind: Tag, Type: uint32(r.uint())})
		}
	default:
		return nil
	}
	for _, l := range [][]Desc{m.Funcs, m.Tags} {
		for _, d := range l {
			r.bad = r.bad || int(d.Type) >= len(m.Types)
		}
	}
	if r.bad {
		return ErrUnknown
	}
	return nil
}

func (m *Module) of(k Kind) *[]Desc {
	return [...]*[]Desc{&m.Funcs, &m.Tables, &m.Memories, &m.Globals, &m.Tags}[k]
}

// Of returns the description of number i of a kind.
func (m *Module) Of(k Kind, i uint32) Desc { return (*m.of(k))[i] }

// Imported is how many of a kind are imported.
func (m *Module) Imported(k Kind) (n int) {
	for _, im := range m.Imports {
		if im.Kind == k {
			n++
		}
	}
	return n
}

// Refs reports whether the module can make references to its functions.
func (m *Module) Refs() bool { return m.elems || len(m.Tables) > 0 }

// These are the names that Relink adds exports under.
func RefName(i int) string    { return fmt.Sprintf("\x00f%d", i) } // a global with a reference to imported function i
func TableName(i int) string  { return fmt.Sprintf("\x00t%d", i) } // table i, of externref
func GlobalName(i int) string { return fmt.Sprintf("\x00g%d", i) } // global i, an externref

// HiddenName finds the function, table, memory or global with that index, exported or not.
func HiddenName(i int) string { return fmt.Sprintf("\x00#%d", i) }

// Relink returns the module as it is run: all imports come from the module
// from, as "0", "1" and so on, and the module is called name. Custom sections
// are gone.
func (m *Module) Relink(from, name string) []byte { return m.relink(from, name, nil, nil, nil) }

func (m *Module) relink(from, name string, stops *Stops, helpers [][3]uint32, code []byte) []byte {
	b := &Builder{}
	b.start(name)
	if len(m.sections) == 0 {
		return b.out
	}
	type extra struct {
		n    int
		body []byte
	}
	var globals, exports, types, funcs, tables extra
	if m.Refs() {
		for i := range m.Imported(Func) {
			at := uint64(len(m.Globals) + globals.n)
			globals.n++
			globals.body = append(globals.body, 0x70, 0, 0xd2)
			globals.body = append(binary.AppendUvarint(globals.body, uint64(i)), 0x0b)
			exports.n++
			exports.body = appendExport(exports.body, RefName(i), Global, at)
		}
	}
	for i, d := range m.Tables {
		if d.Elem == ExternRef && i >= m.Imported(Table) {
			exports.n++
			exports.body = appendExport(exports.body, TableName(i), Table, uint64(i))
		}
	}
	for i, d := range m.Globals {
		if d.Elem == ExternRef && i >= m.Imported(Global) {
			exports.n++
			exports.body = appendExport(exports.body, GlobalName(i), Global, uint64(i))
		}
	}
	if stops != nil {
		stops.On, stops.Entry = uint32(len(m.Globals)+globals.n), uint32(len(m.Globals)+globals.n+1)
		globals.n += 2
		globals.body = append(globals.body, 0x7f, 1, 0x41, 0, 0x0b, 0x7f, 1, 0x41, 0, 0x0b)
		types = extra{3, []byte{0x60, 1, 0x7f, 0, 0x60, 3, 0x7f, 0x7f, 0x7f, 0, 0x60, 0, 0}}
		for _, k := range helpers {
			t := len(m.Types) + 2
			if len(helperType(k[0]).Params) > 0 {
				t--
			}
			funcs.n++
			funcs.body = binary.AppendUvarint(funcs.body, uint64(t))
		}
		tables = extra{1, appendDesc(nil, Desc{Kind: Table, Elem: FuncRef, Limits: Limits{Min: m.slots()}})}
	}
	// more writes section id with what is added to its vector.
	more := func(id byte, body []byte, x *extra) {
		n, l := binary.Uvarint(body)
		b.section(id, append(append(binary.AppendUvarint(nil, n+uint64(x.n)), body[max(l, 0):]...), x.body...))
		x.n = 0
	}
	for _, s := range m.sections {
		if tables.n > 0 && place(s.id) > place(4) {
			more(4, nil, &tables)
		}
		if globals.n > 0 && place(s.id) > place(6) {
			more(6, nil, &globals)
		}
		if exports.n > 0 && place(s.id) > place(7) {
			more(7, nil, &exports)
		}
		switch {
		case stops != nil && s.id == 1:
			more(1, s.body, &types)
		case stops != nil && s.id == 3:
			more(3, s.body, &funcs)
		case stops != nil && s.id == 4:
			more(4, s.body, &tables)
		case stops != nil && s.id == 8:
		case stops != nil && s.id == 10:
			b.section(10, m.stopCode(stops, helpers, code))
		case s.id == 2:
			var c Builder
			for i, im := range m.Imports {
				c.Import(from, fmt.Sprint(i), im.Desc)
			}
			b.section(2, append(binary.AppendUvarint(nil, uint64(c.imports)), c.imported...))
		case s.id == 6 && globals.n > 0:
			more(6, s.body, &globals)
		case s.id == 7 && exports.n > 0:
			more(7, s.body, &exports)
		default:
			b.section(s.id, s.body)
		}
	}
	if globals.n > 0 {
		more(6, nil, &globals)
	}
	if exports.n > 0 {
		more(7, nil, &exports)
	}
	return b.out
}

func appendName(b []byte, s string) []byte {
	return append(binary.AppendUvarint(b, uint64(len(s))), s...)
}

func appendExport(b []byte, name string, k Kind, i uint64) []byte {
	return binary.AppendUvarint(append(appendName(b, name), byte(k)), i)
}

func appendTypes(b []byte, l []ValType) []byte {
	b = binary.AppendUvarint(b, uint64(len(l)))
	for _, t := range l {
		b = append(b, t...)
	}
	return b
}

func appendDesc(b []byte, d Desc) []byte {
	limits := func() {
		f := byte(0)
		for i, on := range []bool{d.Limits.HasMax, d.Limits.Shared, d.Limits.Addr64} {
			if on {
				f |= 1 << i
			}
		}
		b = binary.AppendUvarint(append(b, f), d.Limits.Min)
		if d.Limits.HasMax {
			b = binary.AppendUvarint(b, d.Limits.Max)
		}
	}
	switch d.Kind {
	case Func:
		b = binary.AppendUvarint(b, uint64(d.Type))
	case Tag:
		b = binary.AppendUvarint(append(b, 0), uint64(d.Type))
	case Table:
		b = append(b, d.Elem...)
		limits()
	case Memory:
		limits()
	case Global:
		m := byte(0)
		if d.Mutable {
			m = 1
		}
		b = append(append(b, d.Elem...), m)
	}
	return b
}

// Builder writes a module. Imports of a kind come before what is defined.
type Builder struct {
	out      []byte
	types    []FuncType
	imports  int
	imported []byte
	counts   [5]int // of each kind, for the next index
	own      [5]int
	defs     [5][]byte
	exports  int
	exported []byte
	declared []uint32
	active   [][]byte // segments of elements
	code     []byte
}

func (b *Builder) start(name string) {
	b.out = append(b.out, "\x00asm\x01\x00\x00\x00"...)
	sub := appendName(nil, name)
	body := append(binary.AppendUvarint(append(appendName(nil, "name"), 0), uint64(len(sub))), sub...)
	b.section(0, body)
}

func (b *Builder) section(id byte, body []byte) {
	b.out = append(binary.AppendUvarint(append(b.out, id), uint64(len(body))), body...)
}

// Type returns the index of a signature.
func (b *Builder) Type(t FuncType) uint32 {
	for i, u := range b.types {
		if t.Equal(u) {
			return uint32(i)
		}
	}
	b.types = append(b.types, t)
	return uint32(len(b.types) - 1)
}

func (b *Builder) next(k Kind) uint32 {
	b.counts[k]++
	return uint32(b.counts[k] - 1)
}

// Import adds an import and returns its index among those of its kind.
func (b *Builder) Import(module, name string, d Desc) uint32 {
	b.imports++
	b.imported = append(appendName(appendName(b.imported, module), name), byte(d.Kind))
	b.imported = appendDesc(b.imported, d)
	return b.next(d.Kind)
}

// Func defines a function without locals; body leaves out the final end.
func (b *Builder) Func(t uint32, body []byte) uint32 { return b.define(t, []byte{0}, body) }

// define is Func with a declaration of locals.
func (b *Builder) define(t uint32, locals, body []byte) uint32 {
	b.own[Func]++
	b.defs[Func] = binary.AppendUvarint(b.defs[Func], uint64(t))
	b.code = binary.AppendUvarint(b.code, uint64(len(locals)+len(body)+1))
	b.code = append(append(append(b.code, locals...), body...), 0x0b)
	return b.next(Func)
}

// Define adds a table, a memory, a tag, or a global that begins with init, a
// constant expression without its end.
func (b *Builder) Define(d Desc, init []byte) uint32 {
	b.own[d.Kind]++
	b.defs[d.Kind] = appendDesc(b.defs[d.Kind], d)
	if d.Kind == Global {
		b.defs[Global] = append(append(b.defs[Global], init...), 0x0b)
	}
	return b.next(d.Kind)
}

func (b *Builder) Export(name string, k Kind, i uint32) {
	b.exports++
	b.exported = appendExport(b.exported, name, k, uint64(i))
}

// Declare allows ref.func of function i.
func (b *Builder) Declare(i uint32) { b.declared = append(b.declared, i) }

// Bytes returns the module, called name.
func (b *Builder) Bytes(name string) []byte {
	b.start(name)
	vec := func(id byte, n int, body []byte) {
		if n > 0 {
			b.section(id, append(binary.AppendUvarint(nil, uint64(n)), body...))
		}
	}
	var types []byte
	for _, t := range b.types {
		types = appendTypes(appendTypes(append(types, 0x60), t.Params), t.Results)
	}
	vec(1, len(b.types), types)
	vec(2, b.imports, b.imported)
	vec(3, b.own[Func], b.defs[Func])
	vec(4, b.own[Table], b.defs[Table])
	vec(5, b.own[Memory], b.defs[Memory])
	vec(13, b.own[Tag], b.defs[Tag])
	vec(6, b.own[Global], b.defs[Global])
	vec(7, b.exports, b.exported)
	elems := bytes.Join(b.active, nil)
	if n := len(b.active); len(b.declared) > 0 || n > 0 {
		if len(b.declared) > 0 {
			n++
			elems = binary.AppendUvarint(append(elems, 3, 0), uint64(len(b.declared))) // declarative, of functions
			for _, i := range b.declared {
				elems = binary.AppendUvarint(elems, uint64(i))
			}
		}
		vec(9, n, elems)
	}
	vec(10, b.own[Func], b.code)
	return b.out
}

// Op writes an instruction with an index.
func Op(op byte, i uint32) []byte { return binary.AppendUvarint([]byte{op}, uint64(i)) }
