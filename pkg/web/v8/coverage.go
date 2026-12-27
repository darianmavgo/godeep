package v8

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Coverage says which functions of the page's scripts have run, and how often, for the
// developer tools (V8's debug-coverage.cc), and with blocks also which parts of them, if
// the script was parsed since it began. As there, nothing is optimized meanwhile, for optimized code doesn't count its calls.
type Coverage struct {
	iso     *Isolate
	counts  bool // how often, not only whether
	blocks  bool
	cfg     TierConfig
	scripts map[*Script]map[*ignition.BytecodeArray]bool // whether it has been told of
	roots   map[*ignition.BytecodeArray]int              // whole scripts, and how often they ran
	older   map[*Script]bool                             // those there were before
}

// ScriptCoverage is that of one script.
type ScriptCoverage struct {
	Script    *Script
	Functions []FunctionCoverage
}

// FunctionCoverage is how often a function has run since Coverage was asked last.
// Start and End are offsets in the script, in UTF-16 units.
type FunctionCoverage struct {
	Name       string
	Start, End int
	Count      int
	ByBlock    bool
	Blocks     []ignition.BlockCount // that ran more or less often than what is around them
}

// StartCoverage begins to count. fns are functions there are already, whose counts
// begin at 0. Only the goroutine of iso may ask.
func (iso *Isolate) StartCoverage(counts, blocks bool, fns []*value.Function) {
	if c := iso.cfg.cover; c != nil {
		iso.StopCoverage()
	}
	c := &Coverage{iso: iso, counts: counts, blocks: blocks, cfg: iso.cfg, older: map[*Script]bool{}, scripts: map[*Script]map[*ignition.BytecodeArray]bool{}, roots: map[*ignition.BytecodeArray]int{}}
	iso.cfg.cover = c
	iso.cfg.MaglevThreshold, iso.cfg.TurboshaftThreshold = math.MaxInt, math.MaxInt
	for _, f := range fns {
		if ba, ok := f.Bytecode.(*ignition.BytecodeArray); ok {
			f.CurrentTier = value.TierIgnition
			if ba.Src() != nil && !ba.Src().Internal {
				c.known(ba)
			}
		}
	}
	for src, l := range c.scripts {
		c.older[src] = true
		for ba := range l {
			ba.Top = nil
			if ba.Compiled != nil {
				ba.Maglev, ba.Turboshaft, ba.Loops = nil, nil, nil
			}
			if ba.Feedback != nil {
				ba.Feedback.InvocationCount = 0
			}
		}
	}
}

// StopCoverage ends it.
func (iso *Isolate) StopCoverage() {
	if c := iso.cfg.cover; c != nil {
		iso.cfg.MaglevThreshold, iso.cfg.TurboshaftThreshold = c.cfg.MaglevThreshold, c.cfg.TurboshaftThreshold
		iso.cfg.cover = nil
	}
}

// began tells of a script that is about to run.
func (c *Coverage) began(ba *ignition.BytecodeArray) {
	if src := ba.Src(); src != nil && !src.Internal {
		if ba.End() == 0 {
			c.roots[ba]++
		}
		c.known(ba)
	}
}

// known adds ba and the functions in it that there are by now.
func (c *Coverage) known(ba *ignition.BytecodeArray) {
	l := c.scripts[ba.Src()]
	if l == nil {
		l = map[*ignition.BytecodeArray]bool{}
		c.scripts[ba.Src()] = l
	}
	if _, has := l[ba]; !has {
		l[ba] = false
	}
	if ba.Compiled != nil {
		for _, f := range ba.SubFuncs {
			c.known(f)
		}
	}
}

// Coverage is what has run since it was asked last, or since StartCoverage. It reports
// false if nobody has started it.
func (iso *Isolate) Coverage() (all []ScriptCoverage, ok bool) { return iso.coverage(false) }

// BestCoverage is which functions have run, as far as that is known. It leaves the counts
// for Coverage.
func (iso *Isolate) BestCoverage() []ScriptCoverage {
	all, _ := iso.coverage(true)
	return all
}

func (iso *Isolate) coverage(peek bool) (all []ScriptCoverage, ok bool) {
	c := iso.cfg.cover
	if c == nil {
		return nil, false
	}
	for _, l := range c.scripts {
		for ba := range l { // those in it that have been compiled since
			if ba.Compiled != nil {
				for _, f := range ba.SubFuncs {
					c.known(f)
				}
			}
		}
	}
	for src, l := range c.scripts {
		if s := (ScriptCoverage{src, c.of(src, l, peek)}); len(s.Functions) > 0 {
			all = append(all, s)
		}
	}
	slices.SortFunc(all, func(a, b ScriptCoverage) int { return cmp.Compare(a.Script.ID, b.Script.ID) })
	return all, true
}

func (c *Coverage) of(src *Script, l map[*ignition.BytecodeArray]bool, peek bool) (out []FunctionCoverage) {
	type function struct {
		FunctionCoverage
		root bool
	}
	var fns []function
	var whole *function // a module has two, one of them for its declarations
	for ba, told := range l {
		if ba.Part {
			continue
		}
		n := 0
		if fb := ba.Feedback; fb != nil {
			if n = fb.InvocationCount; !peek {
				fb.InvocationCount = 0
			}
		}
		ran, root := c.roots[ba]
		if root {
			if n = ran; !peek {
				c.roots[ba] = 0
			}
		}
		if peek {
			n = min(n, 1)
		} else if n > 0 && !c.counts {
			if n = 1; told {
				n = 0
			}
			l[ba] = true
		}
		f := function{FunctionCoverage{Name: ba.Name, Start: ba.Start(), End: ba.End(), Count: n}, root}
		if root {
			f.Name, f.Start, f.End = "", 0, len(src.Text)
		}
		if f.End > f.Start && f.End <= len(src.Text) && c.blocks && !peek && !c.older[src] {
			if ba.Compiled != nil && len(ba.Blocks) > 0 {
				f.ByBlock = true
				f.Blocks = blocksOf(ba, &f.FunctionCoverage, c.counts)
			} else if ba.Name == "<instance_members_initializer>" {
				f.ByBlock = src.Blocks != nil // V8 compiles it with the class
			}
		}
		if root {
			if whole != nil {
				if f.ByBlock { // the one with the statements
					f.Count = max(whole.Count, f.Count)
					whole = &f
				}
				whole.Count = max(whole.Count, n)
				continue
			}
			whole = &f
			continue
		}
		if accessor := strings.Fields(ba.Source[:min(4, len(ba.Source))]); ba.IsMethod && len(accessor) == 1 && len(ba.Source) > 3 &&
			(accessor[0] == "get" || accessor[0] == "set") && !strings.HasPrefix(strings.TrimSpace(ba.Source[3:]), "(") && f.Name != "" {
			f.Name = accessor[0] + " " + f.Name
		}
		if f.End > f.Start && f.End <= len(src.Text) {
			fns = append(fns, f)
		}
	}
	if whole != nil {
		fns = append(fns, *whole)
	}
	slices.SortFunc(fns, func(a, b function) int { // outer ones first
		if a.root != b.root {
			if a.root {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(b.End, a.End), cmp.Compare(b.Count, a.Count))
	})
	at := offsets(src.Text)
	var nesting []function
	for _, f := range fns {
		for len(nesting) > 0 && nesting[len(nesting)-1].End <= f.Start {
			nesting = nesting[:len(nesting)-1]
		}
		// One is told of if it or the one around it has run.
		if f.Count == 0 && len(f.Blocks) == 0 && (len(nesting) == 0 || nesting[len(nesting)-1].Count == 0) {
			continue
		}
		nesting = append(nesting, f)
		f.Start, f.End = at(f.Start), at(f.End)
		for i := range f.Blocks {
			b := &f.Blocks[i]
			b.From, b.To = at(b.From), at(b.To)
		}
		out = append(out, f.FunctionCoverage)
	}
	return out
}

// offsets returns what turns an offset in the bytes of s into one in UTF-16 units.
func offsets(s string) func(int) int {
	i := 0
	for i < len(s) && s[i] < 0x80 {
		i++
	}
	if i == len(s) {
		return func(at int) int { return at }
	}
	const every = 1 << 10
	var marks []int // the units before each block
	for at, units := 0, 0; at <= len(s); at += every {
		marks = append(marks, units)
		units += units16(s[at:min(at+every, len(s))])
	}
	return func(at int) int { b := at / every; return marks[b] + units16(s[b*every:at]) }
}

// units16 is how many UTF-16 units begin in s, which may begin or end within a character.
func units16(s string) (n int) {
	for i := range len(s) {
		if c := s[i]; c&0xC0 != 0x80 {
			if n++; c >= 0xF0 {
				n++
			}
		}
	}
	return n
}
