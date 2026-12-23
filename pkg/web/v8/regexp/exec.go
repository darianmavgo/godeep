package regexp

import (
	"context"
	"errors"
	"strings"
)

// ErrStack is returned when a match needs too much backtracking state.
var ErrStack = errors.New("regexp: backtracking stack overflow")

const maxStack = 1 << 23

// frame is a point to go back to. Kinds: fAlt continues at pc with position
// a; fReg restores register pc to a; fMore gives back a character of the
// greedy loop at pc, which matched from b to a; fLess lets the lazy loop at pc
// take one more after a, having taken b.
type frame struct {
	kind uint32
	pc   uint32
	a, b int32
}

const (
	fAlt = iota
	fReg
	fMore
	fLess
)

type matcher struct {
	stack []frame
	reg   []int32
	steps int
}

// Exec looks for a match at or after start, or only at start if the
// expression is sticky. It returns the capture positions in code units, valid
// until the next call, or nil.
func (p *Program) Exec(ctx context.Context, in *Input, start int) ([]int32, error) {
	if start > in.n {
		return nil, nil
	}
	if p.late != nil {
		return nil, p.late
	}
	if p.deep {
		return nil, ErrStack
	}
	if in.u == nil && p.ascii != nil {
		return p.ascii.Exec(ctx, in, start)
	}
	m := &p.m
	if m.reg == nil {
		m.reg = make([]int32, p.nreg)
	}
	if in.u != nil {
		if p.uni && start > 0 && start < in.n && in.u[start]&0xfc00 == 0xdc00 && in.u[start-1]&0xfc00 == 0xd800 {
			start--
		}
		return search(ctx, p, in.u, "", start)
	}
	return search(ctx, p, []byte(in.s), in.s, start)
}

func search[T byte | uint16](ctx context.Context, p *Program, in []T, s string, start int) ([]int32, error) {
	m := &p.m
	for pos := start; pos <= len(in); pos++ {
		if !p.Flags.Sticky {
			if p.anchored && pos > 0 {
				return nil, nil
			}
			if p.prefix != "" && s != "" {
				i := strings.Index(s[pos:], p.prefix)
				if i < 0 {
					return nil, nil
				}
				pos += i
			} else if f := p.first; f != nil {
				for pos < len(in) {
					c := rune(in[pos])
					if f.Has(c) || c >= 0xd800 && c < 0xe000 {
						break
					}
					pos++
				}
				if pos >= len(in) {
					return nil, nil
				}
			}
		}
		for i := range m.reg {
			m.reg[i] = -1
		}
		m.stack = m.stack[:0]
		end, err := run(ctx, p, m, in, pos)
		if cap(m.stack) > 1<<16 {
			m.stack = nil
		}
		if err != nil {
			return nil, err
		}
		if end >= 0 {
			m.reg[0], m.reg[1] = int32(pos), int32(end)
			return m.reg[:2*p.NCap], nil
		}
		if p.Flags.Sticky {
			return nil, nil
		}
		if p.uni && pos+1 < len(in) && uint16(in[pos])&0xfc00 == 0xd800 && uint16(in[pos+1])&0xfc00 == 0xdc00 {
			pos++
		}
	}
	return nil, nil
}

// next reads the code point at i and returns its width.
func next[T byte | uint16](in []T, i int) (rune, int) {
	c := rune(in[i])
	if c&0xfc00 == 0xd800 && i+1 < len(in) {
		if d := rune(in[i+1]); d&0xfc00 == 0xdc00 {
			return (c-0xd800)<<10 + d - 0xdc00 + 0x10000, 2
		}
	}
	return c, 1
}

// prev reads the code point that ends before i.
func prev[T byte | uint16](in []T, i int) (rune, int) {
	c := rune(in[i-1])
	if c&0xfc00 == 0xdc00 && i > 1 {
		if d := rune(in[i-2]); d&0xfc00 == 0xd800 {
			return (d-0xd800)<<10 + c - 0xdc00 + 0x10000, 2
		}
	}
	return c, 1
}

func (m *matcher) set(r int, v int32) {
	m.stack = append(m.stack, frame{kind: fReg, pc: uint32(r), a: m.reg[r]})
	m.reg[r] = v
}

// may reports whether something that starts with s can match at pos.
func may[T byte | uint16](s *Set, in []T, pos int, uni bool) bool {
	if s == nil {
		return true
	}
	if pos >= len(in) {
		return false
	}
	c := rune(in[pos])
	if uni && c&0xfc00 == 0xd800 {
		c, _ = next(in, pos)
	}
	return s.Has(c)
}

func run[T byte | uint16](ctx context.Context, p *Program, m *matcher, in []T, pos int) (int, error) {
	code := p.code
	pc := 0
	wide := ^T(0) > 255
	for {
		i := &code[pc]
		pc++
		ok := true
		switch i.op {
		case opMatch:
			return pos, nil
		case opFail:
			ok = false
		case opStr:
			if pos+len(i.str) > len(in) {
				ok = false
				break
			}
			for k, u := range i.str {
				if uint16(in[pos+k]) != u {
					ok = false
					break
				}
			}
			pos += len(i.str)
		case opStrBack:
			at := pos - len(i.str)
			if at < 0 {
				ok = false
				break
			}
			for k, u := range i.str {
				if uint16(in[at+k]) != u {
					ok = false
					break
				}
			}
			pos = at
		case opSet:
			if pos < len(in) && i.set.Has(rune(in[pos])) {
				pos++
			} else {
				ok = false
			}
		case opSetU:
			if pos >= len(in) {
				ok = false
				break
			}
			c, w := next(in, pos)
			ok = i.set.Has(c)
			pos += w
		case opSetBack:
			if pos > 0 && i.set.Has(rune(in[pos-1])) {
				pos--
			} else {
				ok = false
			}
		case opSetBackU:
			if pos == 0 {
				ok = false
				break
			}
			c, w := prev(in, pos)
			ok = i.set.Has(c)
			pos -= w
		case opSplit:
			switch {
			case i.set != nil && !may(i.set, in, pos, p.uni):
				pc = i.y
			case i.set2 != nil && !may(i.set2, in, pos, p.uni):
				pc = i.x
			default:
				m.stack = append(m.stack, frame{kind: fAlt, pc: uint32(i.y), a: int32(pos)})
				pc = i.x
			}
		case opJmp:
			pc = i.x
		case opSave, opMark:
			m.set(i.x, int32(pos))
		case opReset:
			for r := i.x; r < i.y; r++ {
				if m.reg[r] != -1 {
					m.set(r, -1)
				}
			}
		case opAssert:
			ok = assert(i, in, pos)
		case opBackref:
			pos, ok = backref(p, m, i, in, pos)
		case opLoop:
			n, from := 0, pos
			uni := i.uni && wide
			for (i.max < 0 || n < i.max) && (i.greedy || n < i.min) {
				if pos >= len(in) {
					break
				}
				c, w := rune(in[pos]), 1
				if uni {
					c, w = next(in, pos)
				}
				if !i.set.Has(c) {
					break
				}
				pos += w
				if n++; n == i.min {
					from = pos
				}
			}
			switch {
			case n < i.min:
				ok = false
			case i.greedy:
				if pos > from && !i.fold {
					m.stack = append(m.stack, frame{kind: fMore, pc: uint32(pc - 1), a: int32(pos), b: int32(from)})
				}
			case i.max < 0 || n < i.max:
				m.stack = append(m.stack, frame{kind: fLess, pc: uint32(pc - 1), a: int32(pos), b: int32(n)})
			}
		case opInit:
			m.set(i.x, 0)
		case opTest:
			n := int(m.reg[i.x])
			switch {
			case n < i.min:
				m.set(i.x+1, int32(pos))
			case i.max >= 0 && n >= i.max:
				pc = i.y
			case i.greedy:
				if i.set != nil && !may(i.set, in, pos, p.uni) {
					pc = i.y
					break
				}
				m.stack = append(m.stack, frame{kind: fAlt, pc: uint32(i.y), a: int32(pos)})
				m.set(i.x+1, int32(pos))
			default:
				// The body starts after this instruction, whose register
				// has to be set first: opMark is not there, so note it now.
				m.set(i.x+1, int32(pos))
				m.stack = append(m.stack, frame{kind: fAlt, pc: uint32(pc), a: int32(pos)})
				pc = i.y
			}
		case opEnd:
			n := m.reg[i.x]
			if int32(pos) == m.reg[i.x+1] {
				if int(n) >= i.min {
					ok = false
					break
				}
				n = int32(i.min) - 1 // further empty rounds change nothing
			}
			m.set(i.x, n+1)
			pc = i.y
		case opMoved:
			ok = int32(pos) != m.reg[i.x]
		case opLook:
			m.reg[i.x], m.reg[i.x+1] = int32(len(m.stack)), int32(pos)
		case opNegLook:
			m.reg[i.x] = int32(len(m.stack))
			m.stack = append(m.stack, frame{kind: fAlt, pc: uint32(i.y), a: int32(pos)})
		case opLookEnd:
			// Forget the alternatives inside, but not how to undo captures.
			at := int(m.reg[i.x])
			keep := m.stack[:at]
			for _, f := range m.stack[at:] {
				if f.kind == fReg {
					keep = append(keep, f)
				}
			}
			m.stack = keep
			pos = int(m.reg[i.x+1])
		case opNegEnd:
			at := int(m.reg[i.x])
			for len(m.stack) > at {
				f := m.stack[len(m.stack)-1]
				m.stack = m.stack[:len(m.stack)-1]
				if f.kind == fReg {
					m.reg[f.pc] = f.a
				}
			}
			ok = false
		}
		if m.steps++; m.steps&0xffff == 0 {
			if err := ctx.Err(); err != nil {
				return -1, err
			}
			if len(m.stack) > maxStack {
				return -1, ErrStack
			}
		}
		if ok {
			continue
		}
	back:
		for {
			if m.steps++; m.steps&0xffff == 0 {
				if err := ctx.Err(); err != nil {
					return -1, err
				}
			}
			if len(m.stack) == 0 {
				return -1, nil
			}
			top := len(m.stack) - 1
			f := &m.stack[top]
			switch f.kind {
			case fReg:
				m.reg[f.pc] = f.a
				m.stack = m.stack[:top]
			case fAlt:
				pc, pos = int(f.pc), int(f.a)
				m.stack = m.stack[:top]
				break back
			case fMore:
				i := &code[f.pc]
				pos = int(f.a)
				for {
					pos--
					if i.uni && wide && pos > int(f.b) && uint16(in[pos])&0xfc00 == 0xdc00 && uint16(in[pos-1])&0xfc00 == 0xd800 {
						pos--
					}
					if pos <= int(f.b) || i.set2 == nil || may(i.set2, in, pos, i.uni) {
						break
					}
				}
				pc = int(f.pc) + 1
				if pos <= int(f.b) {
					m.stack = m.stack[:top]
				} else {
					f.a = int32(pos)
				}
				break back
			case fLess:
				i := &code[f.pc]
				pos = int(f.a)
				n := int(f.b)
				found := false
				for pos < len(in) && (i.max < 0 || n < i.max) {
					c, w := rune(in[pos]), 1
					if i.uni && wide {
						c, w = next(in, pos)
					}
					if !i.set.Has(c) {
						break
					}
					pos += w
					n++
					if i.set2 == nil || may(i.set2, in, pos, i.uni) {
						found = true
						break
					}
				}
				if !found {
					m.stack = m.stack[:top]
					continue
				}
				f.a, f.b = int32(pos), int32(n)
				pc = int(f.pc) + 1
				break back
			}
		}
	}
}

func lineEnd(c rune) bool { return c == '\n' || c == '\r' || c == 0x2028 || c == 0x2029 }

func assert[T byte | uint16](i *inst, in []T, pos int) bool {
	switch i.assert {
	case aBegin:
		return pos == 0
	case aEnd:
		return pos == len(in)
	case aLineBegin:
		return pos == 0 || lineEnd(rune(in[pos-1]))
	case aLineEnd:
		return pos == len(in) || lineEnd(rune(in[pos]))
	case aLastEnd:
		n := len(in) - pos
		return n == 0 || n == 1 && lineEnd(rune(in[pos])) || n == 2 && in[pos] == 13 && in[pos+1] == 10
	}
	w := setWord
	if i.fold {
		w = setWordFold
	}
	a := pos > 0 && w.Has(rune(in[pos-1]))
	b := pos < len(in) && w.Has(rune(in[pos]))
	return (a != b) == (i.assert == aWord)
}

func backref[T byte | uint16](p *Program, m *matcher, i *inst, in []T, pos int) (int, bool) {
	from, to := -1, -1
	for _, r := range i.refs {
		if m.reg[2*r] >= 0 && m.reg[2*r+1] >= 0 {
			from, to = int(m.reg[2*r]), int(m.reg[2*r+1])
		}
	}
	if from < 0 {
		return pos, true
	}
	n := to - from
	at := pos
	if i.behind {
		at = pos - n
	}
	if at < 0 || at+n > len(in) {
		return pos, false
	}
	if !i.fold {
		for k := 0; k < n; k++ {
			if in[from+k] != in[at+k] {
				return pos, false
			}
		}
	} else {
		for k := 0; k < n; {
			a, w := rune(in[from+k]), 1
			b := rune(in[at+k])
			if p.uni {
				a, w = next(in[:to], from+k)
				b, _ = next(in[:at+n], at+k)
			}
			if a != b && canon(a, p.uni) != canon(b, p.uni) {
				return pos, false
			}
			k += w
		}
	}
	if !i.behind {
		at += n
	}
	// With the u flag a match never ends inside a surrogate pair.
	if p.uni && n > 0 && at > 0 && at < len(in) && rune(in[at-1])&^0x3ff == 0xd800 && rune(in[at])&^0x3ff == 0xdc00 {
		return pos, false
	}
	return at, true
}
