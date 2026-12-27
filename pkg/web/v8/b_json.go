package v8

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// jsonNode remembers the source text of a parsed value, for revivers.
type jsonNode struct {
	val  V
	src  string
	list []*jsonNode
	obj  map[string]*jsonNode
}

type jsonParser struct {
	iso   *Isolate
	ctx   Ctx
	s     string
	i     int
	depth int
	n     int
	track bool
}

func (p *jsonParser) where(at int) string {
	line, col := 1, 1
	u := 0
	for i := 0; i < at; {
		r, n := value.DecodeRune(p.s[i:])
		u++
		if r > 0xffff {
			u++
			col++
		}
		col++
		if r == '\n' || r == '\r' && !(i+1 < at && p.s[i+1] == '\n') {
			line, col = line+1, 1
		}
		i += n
	}
	return fmt.Sprintf(" in JSON at position %d (line %d column %d)", u, line, col)
}

func (p *jsonParser) fail(at int, msg string) error {
	if msg == "Unexpected non-whitespace character after" {
		return p.iso.throw("SyntaxError", "%s%s", msg, p.where(at)[3:])
	}
	return p.iso.throw("SyntaxError", "%s%s", msg, p.where(at))
}

// unexpected reports the character at i, or msg where V8 has a text for it.
func (p *jsonParser) unexpected(msg string) error {
	if p.i >= len(p.s) {
		return p.iso.throw("SyntaxError", "Unexpected end of JSON input")
	}
	if msg != "" {
		return p.fail(p.i, msg)
	}
	switch c := p.s[p.i]; {
	case c == '"':
		return p.fail(p.i, "Unexpected string")
	case c >= '0' && c <= '9' || c == '-':
		return p.fail(p.i, "Unexpected number")
	}
	switch p.s {
	case "NaN", "Infinity", "undefined", "[object Object]":
		return p.iso.throw("SyntaxError", "\"%s\" is not valid JSON", p.s)
	}
	_, n := value.DecodeRune(p.s[p.i:])
	tok := p.s[p.i : p.i+n]
	const around = 10
	src := str(p.s)
	l, pos := src.StrLen(), str(p.s[:p.i]).StrLen()
	if l <= 4*around {
		return p.iso.throw("SyntaxError", "Unexpected token '%s', \"%s\" is not valid JSON", tok, p.s)
	}
	from, to, a, b := 0, l, "", ""
	if pos >= around {
		from, a = pos-around, "..."
	}
	if pos < l-around {
		to, b = pos+around, "..."
	}
	if pos < around {
		from, a = 0, ""
	}
	if pos >= l-around {
		to, b = l, ""
	}
	return p.iso.throw("SyntaxError", "Unexpected token '%s', %s\"%s\"%s is not valid JSON", tok, a, slice(src, from, to).Str(), b)
}

func (p *jsonParser) space() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		default:
			return
		}
	}
}

func (p *jsonParser) str() (string, error) {
	p.i++
	start := p.i
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == '"' {
			s := p.s[start:p.i]
			p.i++
			return s, nil
		}
		if c == '\\' {
			break
		}
		if c < 0x20 {
			return "", p.fail(p.i, "Bad control character in string literal")
		}
		p.i++
	}
	b := []byte(p.s[start:p.i])
	wide := false
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c == '"':
			p.i++
			if wide {
				return value.DecodeUTF16(value.EncodeUTF16(string(b))), nil
			}
			return string(b), nil
		case c < 0x20:
			return "", p.fail(p.i, "Bad control character in string literal")
		case c != '\\':
			b = append(b, c)
			p.i++
			continue
		}
		p.i++
		if p.i >= len(p.s) {
			break
		}
		switch c = p.s[p.i]; c {
		case '"', '\\', '/':
			b = append(b, c)
		case 'b':
			b = append(b, '\b')
		case 'f':
			b = append(b, '\f')
		case 'n':
			b = append(b, '\n')
		case 'r':
			b = append(b, '\r')
		case 't':
			b = append(b, '\t')
		case 'u':
			r := rune(0)
			for k := 1; k <= 4; k++ {
				if p.i+k >= len(p.s) {
					p.i = len(p.s)
					return "", p.fail(p.i, "Bad Unicode escape")
				}
				d, err := strconv.ParseUint(p.s[p.i+k:p.i+k+1], 16, 8)
				if err != nil {
					return "", p.fail(p.i+k, "Bad Unicode escape")
				}
				r = r<<4 | rune(d)
			}
			wide = wide || r >= 0xd800 && r < 0xe000
			b = value.AppendRune(b, r)
			p.i += 4
		default:
			return "", p.fail(p.i, "Bad escaped character")
		}
		p.i++
	}
	p.i = len(p.s)
	return "", p.fail(p.i, "Unterminated string")
}

func (p *jsonParser) digits() bool {
	i := p.i
	for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
		p.i++
	}
	return p.i > i
}

func (p *jsonParser) number() (V, error) {
	start := p.i
	if p.s[p.i] == '-' {
		p.i++
		if p.i >= len(p.s) || p.s[p.i] < '0' || p.s[p.i] > '9' {
			return V{}, p.fail(p.i, "No number after minus sign")
		}
	}
	if p.s[p.i] == '0' {
		p.i++
		if p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			return V{}, p.unexpected("")
		}
	} else {
		p.digits()
	}
	if p.i-start <= 9 && (p.i >= len(p.s) || p.s[p.i] != '.' && p.s[p.i]|32 != 'e') {
		n, err := strconv.Atoi(p.s[start:p.i])
		if err == nil && (n != 0 || p.s[start] != '-') {
			return value.Smi(int32(n)), nil
		}
	}
	if p.i < len(p.s) && p.s[p.i] == '.' {
		p.i++
		if !p.digits() {
			return V{}, p.fail(p.i, "Unterminated fractional number")
		}
	}
	if p.i < len(p.s) && p.s[p.i]|32 == 'e' {
		p.i++
		if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
			p.i++
		}
		if !p.digits() {
			return V{}, p.fail(p.i, "Exponent part is missing a number")
		}
	}
	f, _ := strconv.ParseFloat(p.s[start:p.i], 64)
	return num(f), nil
}

func (p *jsonParser) value() (V, *jsonNode, error) {
	p.space()
	if p.n++; p.n&1023 == 0 && p.ctx.Err() != nil {
		return V{}, nil, p.ctx.Err()
	}
	start := p.i
	var v V
	var err error
	if p.i >= len(p.s) {
		return V{}, nil, p.unexpected("")
	}
	switch c := p.s[p.i]; {
	case c == '{', c == '[':
		if p.depth++; p.depth > 100000 { // the parser's own calls are small
			return V{}, nil, p.iso.throw("RangeError", "Maximum call stack size exceeded")
		}
		var nd *jsonNode
		if c == '{' {
			v, nd, err = p.object()
		} else {
			v, nd, err = p.array()
		}
		p.depth--
		return v, nd, err
	case c == '"':
		var s string
		s, err = p.str()
		v = str(s)
	case c == '-' || c >= '0' && c <= '9':
		v, err = p.number()
	default:
		w := ""
		switch c {
		case 't':
			w, v = "true", boolv(true)
		case 'f':
			w, v = "false", boolv(false)
		case 'n':
			w, v = "null", value.Null()
		}
		if w == "" {
			return V{}, nil, p.unexpected("")
		}
		for k := 0; k < len(w); k++ {
			if p.i >= len(p.s) || p.s[p.i] != w[k] {
				return V{}, nil, p.unexpected("")
			}
			p.i++
		}
	}
	if err != nil || !p.track {
		return v, nil, err
	}
	return v, &jsonNode{val: v, src: p.s[start:p.i]}, nil
}

func (p *jsonParser) array() (V, *jsonNode, error) {
	p.i++
	var l []V
	var nd *jsonNode
	if p.track {
		nd = &jsonNode{}
	}
	p.space()
	if p.i < len(p.s) && p.s[p.i] == ']' {
		p.i++
	} else {
		for {
			v, c, err := p.value()
			if err != nil {
				return V{}, nil, err
			}
			l = append(l, v)
			if nd != nil {
				nd.list = append(nd.list, c)
			}
			p.space()
			if p.i < len(p.s) && p.s[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.s) && p.s[p.i] == ']' {
				p.i++
				break
			}
			return V{}, nil, p.unexpected("Expected ',' or ']' after array element")
		}
	}
	v := p.iso.array(l)
	if nd != nil {
		nd.val = v
	}
	return v, nd, nil
}

func (p *jsonParser) object() (V, *jsonNode, error) {
	p.i++
	o := p.iso.newObj(p.iso.objProto)
	v := value.FromObject(o)
	var nd *jsonNode
	if p.track {
		nd = &jsonNode{val: v, obj: map[string]*jsonNode{}}
	}
	p.space()
	if p.i < len(p.s) && p.s[p.i] == '}' {
		p.i++
		return v, nd, nil
	}
	msg := "Expected property name or '}'"
	for {
		p.space()
		if p.i >= len(p.s) || p.s[p.i] != '"' {
			if p.i >= len(p.s) {
				return V{}, nil, p.fail(p.i, msg)
			}
			return V{}, nil, p.unexpected(msg)
		}
		k, err := p.str()
		if err != nil {
			return V{}, nil, err
		}
		p.space()
		if p.i >= len(p.s) || p.s[p.i] != ':' {
			if p.i >= len(p.s) {
				return V{}, nil, p.fail(p.i, "Expected ':' after property name")
			}
			return V{}, nil, p.unexpected("Expected ':' after property name")
		}
		p.i++
		x, c, err := p.value()
		if err != nil {
			return V{}, nil, err
		}
		o.Define(k, x, value.DefaultFlags)
		if nd != nil {
			nd.obj[k] = c
		}
		p.space()
		if p.i < len(p.s) && p.s[p.i] == ',' {
			p.i++
			msg = "Expected double-quoted property name"
			continue
		}
		if p.i < len(p.s) && p.s[p.i] == '}' {
			p.i++
			return v, nd, nil
		}
		if p.i >= len(p.s) {
			return V{}, nil, p.fail(p.i, "Expected ',' or '}' after property value")
		}
		return V{}, nil, p.unexpected("Expected ',' or '}' after property value")
	}
}

// parseJSON parses s; the node is only built when track is set.
func (iso *Isolate) parseJSON(ctx Ctx, s string, track bool) (V, *jsonNode, error) {
	p := &jsonParser{iso: iso, ctx: ctx, s: s, track: track}
	v, nd, err := p.value()
	if err != nil {
		return V{}, nil, err
	}
	p.space()
	if p.i < len(p.s) {
		return V{}, nil, p.unexpected("Unexpected non-whitespace character after")
	}
	return v, nd, nil
}

func (iso *Isolate) revive(ctx Ctx, holder V, key string, fn V, nd *jsonNode) (V, error) {
	if err := iso.CheckDepth(); err != nil {
		return V{}, err
	}
	iso.depth++
	iso.slots += iso.minFrame()
	defer func() { iso.depth--; iso.slots -= iso.minFrame() }()
	v, err := ignition.GetV(ctx, iso, holder, key)
	if err != nil {
		return V{}, err
	}
	if nd != nil && !value.SameValue(nd.val, v) {
		nd = nil
	}
	c := iso.newObj(iso.objProto)
	if v.IsObject() {
		arr, err := iso.isArray(v)
		if err != nil {
			return V{}, err
		}
		each := func(k string, child *jsonNode) error {
			x, err := iso.revive(ctx, v, k, fn, child)
			if err != nil {
				return err
			}
			if x.Kind() == kindUndef {
				_, err = ignition.Delete(ctx, iso, v, k)
			} else {
				_, err = ignition.DefineOwn(ctx, iso, v, k, dataDesc(x))
			}
			return err
		}
		if arr {
			n, err := ignition.LengthOf(ctx, iso, v)
			if err != nil {
				return V{}, err
			}
			for i := 0; i < n; i++ {
				var child *jsonNode
				if nd != nil && i < len(nd.list) {
					child = nd.list[i]
				}
				if err := each(indexKey(i), child); err != nil {
					return V{}, err
				}
			}
		} else {
			keys, err := iso.keysOf(ctx, v, true)
			if err != nil {
				return V{}, err
			}
			for _, k := range keys {
				var child *jsonNode
				if nd != nil {
					child = nd.obj[k]
				}
				if err := each(k, child); err != nil {
					return V{}, err
				}
			}
		}
	} else if nd != nil {
		c.Set("source", str(nd.src))
	}
	k := str(key)
	return iso.Call(ctx, fn, holder, []V{k, v, value.FromObject(c)})
}

func dataDesc(v V) value.PropDesc {
	return value.PropDesc{HasValue: true, Value: v, Writable: true, Enumerable: true, Configurable: true, HasWritable: true, HasEnumerable: true, HasConfigurable: true}
}

// quoteJSON appends s as a JSON string.
func quoteJSON(b []byte, s string) []byte {
	const hex = "0123456789abcdef"
	b = append(b, '"')
	from := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c != '"' && c != '\\' && c != 0xed {
			continue
		}
		if c == 0xed {
			// A lone surrogate is three bytes starting with ED A0..BF.
			if i+2 >= len(s) || s[i+1] < 0xa0 {
				continue
			}
			r := 0xd000 | rune(s[i+1]&0x3f)<<6 | rune(s[i+2]&0x3f)
			b = append(b, s[from:i]...)
			b = append(b, '\\', 'u', 'd', hex[r>>8&15], hex[r>>4&15], hex[r&15])
			i += 2
			from = i + 1
			continue
		}
		b = append(b, s[from:i]...)
		from = i + 1
		switch c {
		case '"', '\\':
			b = append(b, '\\', c)
		case '\b':
			b = append(b, '\\', 'b')
		case '\f':
			b = append(b, '\\', 'f')
		case '\n':
			b = append(b, '\\', 'n')
		case '\r':
			b = append(b, '\\', 'r')
		case '\t':
			b = append(b, '\\', 't')
		default:
			b = append(b, '\\', 'u', '0', '0', hex[c>>4], hex[c&15])
		}
	}
	b = append(b, s[from:]...)
	return append(b, '"')
}

type rawJSON struct{ s string }

type jsonWriter struct {
	iso    *Isolate
	ctx    Ctx
	b      []byte
	fn     V
	keys   []string
	filter bool
	gap    string
	indent string
	stack  []jsonFrame
	n      int
}

type jsonFrame struct {
	v   V
	key string
	idx bool
}

func (w *jsonWriter) newline() {
	if w.gap != "" {
		w.b = append(append(w.b, '\n'), w.indent...)
	}
}

func (w *jsonWriter) circular(at int, key string, idx bool) error {
	name := func(v V) string {
		n := "Object"
		switch v.Kind() {
		case value.KindArray:
			n = "Array"
		case value.KindObject:
			n = ignition.CtorName(v.Obj())
		case value.KindFunction:
			n = "Function"
		}
		return "object with constructor '" + n + "'"
	}
	prop := func(key string, idx bool) string {
		if idx {
			return "index " + key
		}
		return "property '" + key + "'"
	}
	s := "\n    --> starting at " + name(w.stack[at].v)
	l := w.stack[at+1:]
	for i, f := range l {
		if len(l) > 2 && i == 1 {
			s += "\n    |     ..."
			continue
		}
		if len(l) > 2 && i > 1 && i < len(l)-1 {
			continue
		}
		s += "\n    |     " + prop(f.key, f.idx) + " -> " + name(f.v)
	}
	return w.iso.typeError("Converting circular structure to JSON%s\n    --- %s closes the circle", s, prop(key, idx))
}

// write serializes v and reports false for undefined.
func (w *jsonWriter) write(holder func() V, key string, idx bool, v V) (bool, error) {
	iso := w.iso
	if w.n++; w.n&1023 == 0 && w.ctx.Err() != nil {
		return false, w.ctx.Err()
	}
	if v.IsObject() || v.Kind() == value.KindBigInt {
		tj, err := ignition.GetV(w.ctx, iso, v, "toJSON")
		if err != nil {
			return false, err
		}
		if tj.IsCallable() {
			if v, err = iso.Call(w.ctx, tj, v, []V{str(key)}); err != nil {
				return false, err
			}
		}
	}
	if w.fn.Kind() != kindUndef {
		var err error
		if v, err = iso.Call(w.ctx, w.fn, holder(), []V{str(key), v}); err != nil {
			return false, err
		}
	}
	if v.Kind() == value.KindObject {
		if r, ok := v.Obj().Data.(*rawJSON); ok {
			w.b = append(w.b, r.s...)
			return true, nil
		}
		if b := v.Obj().Boxed(); b != nil {
			switch b.Kind() {
			case value.KindSmi, value.KindNumber:
				f, err := ignition.ToNumber(w.ctx, iso, v)
				if err != nil {
					return false, err
				}
				v = num(f)
			case value.KindString:
				s, err := ignition.ToStr(w.ctx, iso, v)
				if err != nil {
					return false, err
				}
				v = str(s)
			case value.KindBool, value.KindBigInt:
				v = *b
			}
		}
	}
	switch v.Kind() {
	case value.KindNull:
		w.b = append(w.b, "null"...)
		return true, nil
	case value.KindBool:
		w.b = strconv.AppendBool(w.b, v.Bool())
		return true, nil
	case value.KindSmi:
		w.b = strconv.AppendInt(w.b, int64(v.Int()), 10)
		return true, nil
	case value.KindNumber:
		if math.IsNaN(v.Num()) || math.IsInf(v.Num(), 0) {
			w.b = append(w.b, "null"...)
		} else {
			w.b = append(w.b, value.NumberToString(v.Num())...)
		}
		return true, nil
	case value.KindString:
		w.b = quoteJSON(w.b, v.Str())
		return true, nil
	case value.KindBigInt:
		return false, iso.typeError("Do not know how to serialize a BigInt")
	}
	if !v.IsObject() || v.IsCallable() {
		return false, nil
	}
	if len(w.b) > maxStringLen {
		return false, iso.throw("RangeError", "Invalid string length")
	}
	id := identity(v)
	for i, f := range w.stack {
		if identity(f.v) == id {
			return false, w.circular(i, key, idx)
		}
	}
	if len(w.stack)+iso.depth > maxDepth {
		return false, iso.throw("RangeError", "Maximum call stack size exceeded")
	}
	w.stack = append(w.stack, jsonFrame{v, key, idx})
	old := w.indent
	w.indent += w.gap
	defer func() { w.stack, w.indent = w.stack[:len(w.stack)-1], old }()
	self := func() V { return v }
	arr, err := iso.isArray(v)
	if err != nil {
		return false, err
	}
	if arr {
		n, err := ignition.LengthOf(w.ctx, iso, v)
		if err != nil {
			return false, err
		}
		w.b = append(w.b, '[')
		for i := 0; i < n; i++ {
			if i > 0 {
				w.b = append(w.b, ',')
			}
			w.newline()
			e, err := ignition.GetIdx(w.ctx, iso, v, i)
			if err != nil {
				return false, err
			}
			k := ""
			if e.IsObject() || w.fn.Kind() != kindUndef || e.Kind() == value.KindBigInt {
				k = indexKey(i)
			}
			ok, err := w.write(self, k, true, e)
			if err != nil {
				return false, err
			}
			if !ok {
				w.b = append(w.b, "null"...)
			}
		}
		w.indent = old
		if n > 0 {
			w.newline()
		}
		w.b = append(w.b, ']')
		return true, nil
	}
	keys := w.keys
	if !w.filter {
		if keys, err = iso.keysOf(w.ctx, v, true); err != nil {
			return false, err
		}
	}
	w.b = append(w.b, '{')
	any := false
	for _, k := range keys {
		e, err := ignition.GetV(w.ctx, iso, v, k)
		if err != nil {
			return false, err
		}
		mark := len(w.b)
		if any {
			w.b = append(w.b, ',')
		}
		w.newline()
		w.b = append(quoteJSON(w.b, k), ':')
		if w.gap != "" {
			w.b = append(w.b, ' ')
		}
		ok, err := w.write(self, k, false, e)
		if err != nil {
			return false, err
		}
		if !ok {
			w.b = w.b[:mark]
			continue
		}
		any = true
	}
	w.indent = old
	if any {
		w.newline()
	}
	w.b = append(w.b, '}')
	return true, nil
}

func (iso *Isolate) stringify(ctx Ctx, v, replacer, space V) (V, error) {
	w := &jsonWriter{iso: iso, ctx: ctx}
	if replacer.IsCallable() {
		w.fn = replacer
	} else if replacer.IsObject() {
		arr, err := iso.isArray(replacer)
		if err != nil {
			return V{}, err
		}
		if arr {
			w.filter = true
			n, err := ignition.LengthOf(ctx, iso, replacer)
			if err != nil {
				return V{}, err
			}
			seen := map[string]bool{}
			for i := 0; i < n; i++ {
				e, err := ignition.GetIdx(ctx, iso, replacer, i)
				if err != nil {
					return V{}, err
				}
				ok := e.Kind() == value.KindString || e.IsNumeric()
				if e.Kind() == value.KindObject && e.Obj().Boxed() != nil {
					k := e.Obj().Boxed().Kind()
					ok = k == value.KindString || k == value.KindSmi || k == value.KindNumber
				}
				if !ok {
					continue
				}
				s, err := ignition.ToStr(ctx, iso, e)
				if err != nil {
					return V{}, err
				}
				if !seen[s] {
					seen[s] = true
					w.keys = append(w.keys, s)
				}
			}
		}
	}
	if space.Kind() == value.KindObject && space.Obj().Boxed() != nil {
		switch space.Obj().Boxed().Kind() {
		case value.KindSmi, value.KindNumber:
			f, err := ignition.ToNumber(ctx, iso, space)
			if err != nil {
				return V{}, err
			}
			space = num(f)
		case value.KindString:
			s, err := ignition.ToStr(ctx, iso, space)
			if err != nil {
				return V{}, err
			}
			space = str(s)
		}
	}
	switch space.Kind() {
	case value.KindSmi, value.KindNumber:
		if f := space.ToNumber(); f >= 1 {
			w.gap = strings.Repeat(" ", int(math.Min(f, 10)))
		}
	case value.KindString:
		w.gap = slice(space, 0, min(10, space.StrLen())).Str()
	}
	ok, err := w.write(func() V {
		o := iso.newObj(iso.objProto)
		o.Set("", v)
		return value.FromObject(o)
	}, "", false, v)
	if !ok || err != nil {
		return V{}, err
	}
	if len(w.b) > maxStringLen {
		return V{}, iso.throw("RangeError", "Invalid string length")
	}
	return str(string(w.b)), nil
}

func (iso *Isolate) installJSON() {
	j := iso.newObj(iso.objProto)
	iso.global.Define("JSON", value.FromObject(j), value.HiddenFlags)
	iso.method(j, "parse", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		s, err := ignition.ToStr(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		fn := arg(a, 1)
		v, nd, err := iso.parseJSON(ctx, s, fn.IsCallable())
		if err != nil || !fn.IsCallable() {
			return v, err
		}
		root := iso.newObj(iso.objProto)
		root.Set("", v)
		return iso.revive(ctx, value.FromObject(root), "", fn, nd)
	})
	iso.method(j, "stringify", 3, func(ctx Ctx, _ V, a []V) (V, error) {
		return iso.stringify(ctx, arg(a, 0), arg(a, 1), arg(a, 2))
	})
	iso.method(j, "rawJSON", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		s, err := ignition.ToStr(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		if s == "" || strings.ContainsAny(s[:1]+s[len(s)-1:], "\t\n\r ") || s[0] == '{' || s[0] == '[' {
			return V{}, iso.throw("SyntaxError", "Invalid value for JSON.rawJSON")
		}
		if _, _, err := iso.parseJSON(ctx, s, false); err != nil {
			return V{}, err
		}
		o := iso.newObj(nil)
		o.Data = &rawJSON{s}
		o.Set("rawJSON", str(s))
		o.Freeze(true)
		return value.FromObject(o), nil
	})
	iso.method(j, "isRawJSON", 1, func(_ Ctx, _ V, a []V) (V, error) {
		if v := arg(a, 0); v.Kind() == value.KindObject {
			_, ok := v.Obj().Data.(*rawJSON)
			return boolv(ok), nil
		}
		return boolv(false), nil
	})
	iso.tag(j, "JSON")
}

// ParseJSON is what the text s, JSON, stands for.
func (iso *Isolate) ParseJSON(ctx Ctx, s string) (V, error) {
	v, _, err := iso.parseJSON(ctx, s, false)
	return v, err
}
