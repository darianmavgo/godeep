package v8

import (
	"slices"
	"sync"
	"time"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Profile says where the time of the page's scripts goes, for the developer tools: a tree
// of the functions that ran when somebody looked, as V8's CpuProfile. Take is for the
// goroutine of the Isolate, Rest for any.
type Profile struct {
	mu    sync.Mutex
	begun time.Time
	nodes []*profileNode
	seen  []profileSample
}

type profileNode struct {
	fn    *value.Function // nil: one of those below
	kids  map[*ignition.BytecodeArray]int
	order []int
	hits  int
	ticks map[int]int // by bytecode offset
}

type profileSample struct {
	at   time.Duration
	node int
}

// The nodes that every profile has.
const (
	profileRoot = iota
	profileProgram
	profileIdle
	profileFixed
)

// ProfileNode is one of the tree. Ids begin at 1, the root's.
type ProfileNode struct {
	Function     string
	Script       *Script // nil: (root), (program) and (idle)
	Line, Column int     // where the function begins, from 0
	Parent       int
	Children     []int
	Hits         int
	Lines        [][2]int // lines from 1, with how often each was seen
}

// ProfileSample is one look: the node that was innermost, and when after the start.
type ProfileSample struct {
	Node int
	At   time.Duration
}

const profileDepth = 255 // frames of a sample, as in V8

// afterTask is added to the time of a sample: where the clock is coarse, as on Windows, the
// task that the function is in may have begun in the same instant, and it goes around it.
const afterTask = 2 * time.Microsecond

func NewProfile() *Profile {
	p := &Profile{begun: time.Now()}
	for range profileFixed {
		p.nodes = append(p.nodes, &profileNode{})
	}
	return p
}

// Take adds what runs in iso now.
func (p *Profile) Take(iso *Isolate) {
	p.mu.Lock()
	defer p.mu.Unlock()
	at, pc := p.where(iso)
	if at != profileProgram {
		node := p.nodes[at]
		if node.ticks == nil {
			node.ticks = map[int]int{}
		}
		node.ticks[pc]++
	}
	p.add(at, time.Since(p.begun)+afterTask)
}

// stack is the node of a stack, the outermost function first.
func (p *Profile) stack(l []*value.Function) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	at := profileRoot
	for _, fn := range l {
		at = p.child(at, fn)
	}
	return at
}

func (p *Profile) where(iso *Isolate) (at, pc int) {
	var stack [profileDepth]*ignition.CallInfo
	n := 0
	for c := iso.top; c != nil && n < len(stack); c = c.Up {
		if c.Fn == nil || c.Fn.Bytecode == nil || iso.hiddenFrame(c.Fn) {
			continue
		}
		stack[n] = c
		n++
	}
	if n == 0 {
		return profileProgram, 0 // a script of the browser's own
	}
	at = profileRoot
	for _, c := range slices.Backward(stack[:n]) {
		at = p.child(at, c.Fn)
	}
	return at, stack[0].PC
}

// Rest adds that no script ran at a time. busy: the page did something else.
func (p *Profile) Rest(at time.Time, busy bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if busy {
		p.add(profileProgram, at.Sub(p.begun))
	} else {
		p.add(profileIdle, at.Sub(p.begun))
	}
}

func (p *Profile) add(node int, at time.Duration) {
	p.nodes[node].hits++
	p.sees(node, at)
}

// Note adds what runs in iso as a profile begins, which isn't one of the regular looks and
// so no hit (V8's ProfilerEventsProcessor::AddCurrentStack).
func (p *Profile) Note(iso *Isolate) {
	p.mu.Lock()
	defer p.mu.Unlock()
	at, _ := p.where(iso)
	p.sees(at, time.Since(p.begun)+afterTask)
}

func (p *Profile) sees(node int, at time.Duration) {
	if n := len(p.seen); n > 0 {
		at = max(at, p.seen[n-1].at)
	}
	p.seen = append(p.seen, profileSample{at, node})
}

func (p *Profile) child(of int, fn *value.Function) int {
	up, ba := p.nodes[of], fn.Bytecode.(*ignition.BytecodeArray)
	if at, ok := up.kids[ba]; ok {
		return at
	}
	if up.kids == nil {
		up.kids = map[*ignition.BytecodeArray]int{}
	}
	at := len(p.nodes)
	p.nodes = append(p.nodes, &profileNode{fn: fn})
	up.kids[ba], up.order = at, append(up.order, at)
	return at
}

// Begun is when it began.
func (p *Profile) Begun() time.Time { return p.begun }

// Tree is the tree and the samples until now. Only the goroutine of the Isolate may ask.
func (p *Profile) Tree() (nodes []ProfileNode, samples []ProfileSample) {
	p.mu.Lock()
	defer p.mu.Unlock()
	nodes = make([]ProfileNode, len(p.nodes))
	for i, name := range []string{"(root)", "(program)", "(idle)"} {
		nodes[i] = ProfileNode{Function: name, Line: -1, Column: -1}
	}
	nodes[profileProgram].Parent, nodes[profileIdle].Parent = profileRoot+1, profileRoot+1
	nodes[profileRoot].Children = []int{profileProgram + 1, profileIdle + 1}
	for i, n := range p.nodes {
		to := &nodes[i]
		to.Hits = n.hits
		for _, k := range n.order {
			to.Children = append(to.Children, k+1)
			nodes[k].Parent = i + 1
		}
		if n.fn == nil {
			continue
		}
		site := callSite{fn: n.fn}
		if to.Function = site.name(); to.Function == "" {
			to.Function = site.inferred()
		}
		ba := site.ba()
		if to.Script = ba.Src(); to.Script == nil {
			continue
		}
		if ba.End() != 0 {
			if l := locationOf(n.fn); l != nil {
				to.Line, to.Column = l.Line, l.Column
			}
		}
		lines := map[int]int{}
		for pc, hits := range n.ticks {
			_, _, line, _ := position(ba, pc)
			lines[line] += hits
		}
		for line, hits := range lines {
			to.Lines = append(to.Lines, [2]int{line, hits})
		}
		slices.SortFunc(to.Lines, func(a, b [2]int) int { return a[0] - b[0] })
	}
	for _, s := range p.seen {
		samples = append(samples, ProfileSample{s.node + 1, s.at})
	}
	return nodes, samples
}
