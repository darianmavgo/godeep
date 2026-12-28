package devtools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/v8"
	"github.com/darianmavgo/gomium/web/v8/ignition"
	"github.com/darianmavgo/gomium/web/v8/regexp"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// Debugger: scripts, breakpoints and steps (V8's v8-debugger-agent-impl.cc).

func init() { Register("Debugger", newDebugger) }

type debugger struct {
	s  *Session
	on bool
	h  *shared // of the page, while on
	w  *world

	scripts map[int]*script
	active  bool // breakpoints are
	skipAll bool
	pauseOn string // exceptions: none, caught, uncaught or all

	byPlace map[string]*placed // breakpoints for scripts that may come
	first   map[string]bool    // instrumentation breakpoints
	ids     map[string][]int   // of the engine
	names   map[int]string     // the other way

	anonymous bool // scripts without an address are ignored
	pattern   *regexp.Program
	ranges    map[int][]v8.Spot // that are ignored
	contexts  []string          // whose scripts are ignored

	skip, enter map[int][]v8.Spot // for the step that goes on
	depth       int               // of the chains of calls that this client wants
	waits       bool              // at the beginning of a script
	why         []because

	texts map[string]*wat // of modules, that are read piece by piece
	wats  int
}

// script is one that a client has been told of.
type script struct {
	*v8.Script
	e                    *engine
	url, sourceMap, hash string
	named, failed        bool // by a comment in it
}

// placed is a breakpoint by address.
type placed struct {
	kind      int
	selector  string
	at        v8.Spot
	condition string
	hint      *hint
}

// hint finds the place of a breakpoint again in a script that has changed a little.
type hint struct {
	text   string
	prefix string // between where it was wanted and where it is
	has    bool
}

type because struct {
	reason string
	data   any
}

// Kinds of breakpoints, in their ids (BreakpointType).
const (
	byURL = iota + 1
	byPattern
	byHash
	byScript
	byDebug
	byMonitor
	byEntry
	byStart
)

var (
	errDebugOff        = errors.New("Debugger agent is not enabled")
	errNotPaused       = errors.New("Can only perform operation while paused.")
	errBreakpointThere = errors.New("Breakpoint at specified location already exists.")
)

func newDebugger(s *Session) Part {
	d := &debugger{s: s, active: true}
	d.clear()
	s.debug = d
	on := func(do Command) Command {
		return func(c *Call) (any, error) {
			if !d.on {
				return nil, errDebugOff
			}
			return do(c)
		}
	}
	paused := func(do Command) Command {
		return func(c *Call) (any, error) {
			if d.h == nil || !d.h.paused {
				return nil, errNotPaused
			}
			return do(c)
		}
	}
	return Part{
		Commands: Commands{
			"enable":                       d.enable,
			"disable":                      func(*Call) (any, error) { d.disable(); return nil, nil },
			"getPossibleBreakpoints":       d.possible,
			"setBreakpoint":                d.setBreakpoint,
			"setBreakpointByUrl":           d.setByURL,
			"setBreakpointOnFunctionCall":  on(d.setOnCall),
			"setInstrumentationBreakpoint": on(d.setFirst),
			"removeBreakpoint":             on(d.remove),
			"setBreakpointsActive":         d.setActive,
			"setSkipAllPauses":             d.setSkipAll,
			"setPauseOnExceptions":         on(d.setPauseOn),
			"pause":                        on(d.pause),
			"resume":                       paused(d.resume),
			"stepOver":                     paused(d.stepOver),
			"stepInto":                     paused(d.stepInto),
			"stepOut":                      paused(d.stepOut),
			"pauseOnAsyncCall":             func(*Call) (any, error) { return nil, nil },
			"continueToLocation":           on(paused(d.continueTo)),
			"restartFrame":                 paused(d.restart),
			"evaluateOnCallFrame":          paused(d.evaluate),
			"setVariableValue":             on(paused(d.setVariable)),
			"setReturnValue":               on(paused(d.setReturn)),
			"getScopeChain":                on(paused(d.scopeChain)),
			"getScriptSource":              on(d.source),
			"searchInContent":              d.search,
			"getWasmBytecode":              on(d.bytecode),
			"disassembleWasmModule":        on(d.disassemble),
			"nextWasmDisassemblyChunk":     on(d.disassembled),
			"setScriptSource": on(func(*Call) (any, error) {
				return nil, errors.New("setScriptSource functionality no longer available")
			}),
			"getStackTrace":                d.stackTrace,
			"setAsyncCallStackDepth":       d.setDepth,
			"setBlackboxPatterns":          d.setPatterns,
			"setBlackboxExecutionContexts": d.setContexts,
			"setBlackboxedRanges":          d.setRanges,
		},
		Page: func(*content.Page) {
			if d.on {
				d.detach()
				d.attach()
			}
		},
		Close: d.disable,
	}
}

func (d *debugger) clear() {
	d.scripts, d.byPlace, d.first = map[int]*script{}, map[string]*placed{}, map[string]bool{}
	d.ids, d.names, d.ranges = map[string][]int{}, map[int]string{}, map[int][]v8.Spot{}
	d.skip, d.enter, d.why, d.texts = nil, nil, nil, nil
	d.pauseOn, d.skipAll, d.pattern = "none", false, nil
}

func (d *debugger) enable(c *Call) (any, error) {
	var in struct {
		Most *float64 `json:"maxScriptsCacheSize"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	answer := map[string]any{"debuggerId": d.id()}
	if !d.on {
		d.on = true
		d.attach()
	}
	return answer, nil
}

// id is the debugger's name for the page.
func (d *debugger) id() string {
	h := sha256.Sum256([]byte(d.s.FrameID()))
	return fmt.Sprintf("%d.%d", int64(uint64(h[0])<<48|uint64(h[1])<<40|uint64(h[2])<<32|uint64(h[3])<<24|uint64(h[4])+1), int64(uint64(h[5])<<48|uint64(h[6])<<40|uint64(h[7])<<32|uint64(h[8])<<24|uint64(h[9])+1))
}

// attach begins with the page shown.
func (d *debugger) attach() {
	w, err := d.s.run.world()
	h := d.s.shared.Load()
	if err != nil || h == nil {
		return
	}
	d.w, d.h = w, h
	h.attach(d)
	d.exceptions()
	for _, e := range h.all() {
		d.came(e)
	}
	if d.active {
		h.activate(1)
	}
	if h.paused {
		d.stopped(nil)
	}
}

// came tells of the scripts that e has.
func (d *debugger) came(e *engine) {
	defer d.h.in(e)()
	for _, s := range e.iso.Scripts() {
		d.parsed(s, false)
	}
}

// here is the world whose script runs or has stopped, else that of the page. It is nil if
// this client hasn't been told of the frame yet.
func (d *debugger) here() *world {
	if d.h.at == nil || d.h.at.page == d.w.page {
		return d.w
	}
	for _, w := range d.s.run.frames {
		if w.page == d.h.at.page {
			return w
		}
	}
	return nil
}

func (d *debugger) detach() {
	h := d.h
	if h == nil {
		return
	}
	if !h.left.Load() {
		for id := range d.names {
			h.removeBreakpoint(id)
		}
		if d.active {
			h.activate(-1)
		}
	}
	clear(d.scripts)
	clear(d.ids)
	clear(d.names)
	clear(d.ranges)
	d.skip, d.enter, d.why, d.waits = nil, nil, nil, false
	d.h, d.w = nil, nil
	h.detach(d)
}

func (d *debugger) disable() {
	if d.on {
		d.on = false
		d.detach()
		d.clear()
		d.depth = 0
		if h := d.s.shared.Load(); h != nil {
			h.chain()
		}
	}
}

func scriptNumber(id string) int {
	n, err := strconv.Atoi(id)
	if err != nil {
		return -1
	}
	return n
}

type location struct {
	Script string `json:"scriptId"`
	Line   int    `json:"lineNumber"`
	Column *int   `json:"columnNumber,omitempty"`
}

func (l *location) place() v8.Spot {
	p := v8.Spot{Line: l.Line}
	if l.Column != nil {
		p.Column = *l.Column
	}
	return p
}

func locate(s *v8.Script, p v8.Spot) *location {
	return &location{strconv.Itoa(s.ID), p.Line, &p.Column}
}

// --- Scripts ---

// parsed tells of a new script (didParseSource).
func (d *debugger) parsed(s *v8.Script, failed bool) {
	w := d.here()
	if w == nil || d.scripts[s.ID] != nil && s.Wasm == nil { // each module that is the same is told of
		return
	}
	rt := w.page.Runtime
	x := &script{Script: s, e: d.h.at, url: s.Magic("sourceURL"), sourceMap: s.Magic("sourceMappingURL"), failed: failed}
	name := rt.AddressOf(s)
	if x.named = x.url != ""; !x.named {
		x.url = name
	} else if s.From == "" && name == x.url {
		name = "" // it has none but that in its comment
	}
	sum := sha256.Sum256([]byte(s.Text)) // Script::GetScriptHash
	x.hash = hex.EncodeToString(sum[:])
	d.scripts[s.ID] = x
	x.e.d.ForgetIgnored()
	var end v8.Spot
	endLine, endColumn := 1, 1
	if s.Wasm == nil {
		end = v8.PlaceOf(s, len(s.Text))
		endLine, endColumn = s.Line(len(s.Text)) // in its document
	}
	of, kind := d.s.run.madeIn(w, s.Realm), "default"
	if of.own != nil {
		kind = "isolated"
	}
	e := map[string]any{"scriptId": strconv.Itoa(s.ID), "url": x.url, "startLine": s.AtLine, "startColumn": s.AtCol,
		"endLine": endLine - 1, "endColumn": endColumn - 1, "executionContextId": of.id, "hash": x.hash, "buildId": s.Magic("debugId"),
		"sourceMapURL": x.sourceMap, "length": value.UTF16Len(s.Text), "hasSourceURL": x.named, "isModule": s.Module, "scriptLanguage": "JavaScript", "embedderName": name}
	if s.Wasm != nil {
		x.tellWasm(e)
	}
	if d.s.worker() == nil {
		id, _ := d.s.run.frameOf(w)
		e["executionContextAuxData"] = map[string]any{"isDefault": of.own == nil, "type": kind, "frameId": id}
	}
	if t := trace(rt, w.in.PageFrames(1), w.in.LedHere()); t != nil {
		e["stackTrace"] = t
	}
	if failed {
		d.s.Event("Debugger.scriptFailedToParse", e)
		return
	}
	e["isLiveEdit"] = false
	type resolved struct {
		ID string    `json:"breakpointId"`
		At *location `json:"location"`
	}
	var l []resolved
	for _, id := range slices.Sorted(maps.Keys(d.byPlace)) {
		b := d.byPlace[id]
		if !d.matches(x, b.kind, b.selector) {
			continue
		}
		if at := d.set(id, x, b.condition, b.hint.adjust(s, b.at)); at != nil {
			l = append(l, resolved{id, at})
		}
	}
	e["isLiveEdit"] = false
	if len(l) > 0 {
		e["resolvedBreakpoints"] = l
	}
	d.s.Event("Debugger.scriptParsed", e)
	for _, r := range l {
		d.s.Event("Debugger.breakpointResolved", r)
	}
	d.atStart(x, end)
}

// atStart sets an instrumentation breakpoint, if there is one for x.
func (d *debugger) atStart(x *script, end v8.Spot) {
	if len(d.first) == 0 || d.ignores(x.Script, v8.Spot{}, end) {
		return
	}
	id := "8:beforeScriptExecution"
	if !d.first[id] {
		if id = "8:beforeScriptWithSourceMapExecution"; x.sourceMap == "" || !d.first[id] {
			return
		}
	}
	if b := x.e.d.SetFirst(x.Script); b != nil {
		d.names[b.ID] = id
		d.ids[id] = append(d.ids[id], b.ID)
	}
}

func (d *debugger) source(c *Call) (any, error) {
	var in struct {
		Script string `json:"scriptId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	x := d.scripts[scriptNumber(in.Script)]
	if x == nil {
		return nil, errors.New("No script for id: " + in.Script)
	}
	if x.Wasm != nil {
		b, err := x.bytecode()
		return map[string]any{"scriptSource": "", "bytecode": b}, err
	}
	return map[string]any{"scriptSource": x.Text}, nil
}

// jsPattern compiles one of the protocol's, which are JavaScript's.
func jsPattern(text string, caseSensitive bool) (*regexp.Program, error) {
	return regexp.Compile(text, regexp.Flags{IgnoreCase: !caseSensitive})
}

func finds(p *regexp.Program, s string) bool {
	m, err := p.Exec(context.Background(), regexp.NewInput(value.FromString(s)), 0)
	return err == nil && m != nil
}

func (d *debugger) search(c *Call) (any, error) {
	var in struct {
		Script  string `json:"scriptId"`
		Query   string `json:"query"`
		Case    bool   `json:"caseSensitive"`
		IsRegex bool   `json:"isRegex"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	x := d.scripts[scriptNumber(in.Script)]
	if x == nil {
		return nil, errors.New("No script for id: " + in.Script)
	}
	if !in.IsRegex {
		var b strings.Builder
		for _, r := range in.Query {
			if strings.ContainsRune(`[](){}+-*.,?\^$|`, r) {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
		in.Query = b.String()
	}
	found := []any{}
	if p, err := jsPattern(in.Query, in.Case); err == nil && in.Query != "" {
		for i, line := range strings.Split(x.Text, "\n") {
			if line = strings.TrimSuffix(line, "\r"); finds(p, line) {
				found = append(found, map[string]any{"lineNumber": i, "lineContent": line})
			}
		}
	}
	return map[string]any{"result": found}, nil
}

// --- Breakpoints ---

func (d *debugger) matches(x *script, kind int, selector string) bool {
	switch kind {
	case byURL:
		return x.url == selector
	case byHash:
		return x.hash == selector
	case byScript:
		return strconv.Itoa(x.ID) == selector
	case byPattern:
		p, err := jsPattern(selector, true)
		return err == nil && finds(p, x.url)
	}
	return false
}

// set sets one in x, and returns where it is now.
func (d *debugger) set(id string, x *script, condition string, at v8.Spot) *location {
	if x == nil || x.failed || x.e.d == nil {
		return nil
	}
	b := x.e.d.SetBreakpoint(x.Script, at, condition)
	if b == nil {
		return nil
	}
	d.keep(id, b)
	return locate(x.Script, b.Place())
}

func (d *debugger) keep(id string, b *v8.Breakpoint) {
	d.names[b.ID] = id
	d.ids[id] = append(d.ids[id], b.ID)
}

const mostHint, farthestHint = 128, 800

func hintOf(s *v8.Script, wanted, is v8.Spot) *hint {
	at, ok := v8.OffsetOf(s, is)
	from, ok2 := v8.OffsetOf(s, wanted)
	if !ok || !ok2 {
		return nil
	}
	raw := s.Text[at:]
	if n := 0; len(raw) > mostHint {
		for i := range raw {
			if n++; n > mostHint {
				raw = raw[:i]
				break
			}
		}
	}
	text := strings.TrimLeft(raw, " \t\r\n\f\v")
	lead := len(raw) - len(text)
	text = strings.TrimSpace(text)
	if i := strings.IndexAny(text, "\r\n;"); i >= 0 {
		text = text[:i]
	}
	h := &hint{text: text}
	if from <= at {
		h.prefix, h.has = s.Text[from:at+lead], true
	}
	return h
}

func (h *hint) adjust(s *v8.Script, p v8.Spot) v8.Spot {
	if h == nil || h.text == "" {
		return p
	}
	at, ok := v8.OffsetOf(s, p)
	if !ok {
		return p
	}
	if h.has && strings.HasPrefix(s.Text[at:], h.prefix+h.text) {
		return v8.PlaceOf(s, at+len(h.prefix))
	}
	from := max(at-farthestHint, 0)
	area := s.Text[from:min(at+max(farthestHint, len(h.prefix)+len(h.text)), len(s.Text))]
	off := at - from
	next := strings.Index(area[off:], h.text)
	prev := strings.LastIndex(area[:min(off+len(h.text), len(area))], h.text)
	switch {
	case next < 0 && prev < 0:
		return p
	case next < 0 || prev >= 0 && next >= off-prev:
		next = prev - off
	}
	return v8.PlaceOf(s, at+next)
}

// order gives the scripts by their numbers as texts, as V8 goes through them.
func (d *debugger) order() []*script {
	l := slices.Collect(maps.Values(d.scripts))
	slices.SortFunc(l, func(a, b *script) int { return a.ID - b.ID })
	return l
}

func (d *debugger) setByURL(c *Call) (any, error) {
	var in struct {
		Line      int     `json:"lineNumber"`
		URL       *string `json:"url"`
		Regex     *string `json:"urlRegex"`
		Hash      *string `json:"scriptHash"`
		Column    *int    `json:"columnNumber"`
		Condition string  `json:"condition"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !d.on {
		return nil, errDebugOff
	}
	b := &placed{at: v8.Spot{Line: in.Line}, condition: in.Condition}
	n := 0
	for i, s := range []*string{in.URL, in.Regex, in.Hash} {
		if s != nil {
			n++
			b.kind, b.selector = byURL+i, *s
		}
	}
	if n != 1 {
		return nil, errors.New("Either url or urlRegex or scriptHash must be specified.")
	}
	if in.Column != nil {
		if b.at.Column = *in.Column; b.at.Column < 0 {
			return nil, errors.New("Incorrect column number")
		}
	}
	id := fmt.Sprintf("%d:%d:%d:%s", b.kind, b.at.Line, b.at.Column, b.selector)
	if d.s.worker() == nil { // of the browser, which keeps them (content's DebuggerHandler)
		id = "br:" + id
	}
	if d.byPlace[id] != nil {
		return nil, errBreakpointThere
	}
	l := []*location{}
	for _, x := range d.order() {
		if !d.matches(x, b.kind, b.selector) {
			continue
		}
		at := d.set(id, x, b.condition, b.hint.adjust(x.Script, b.at))
		if at == nil {
			continue
		}
		if b.kind != byPattern {
			b.hint = hintOf(x.Script, b.at, at.place())
		}
		l = append(l, at)
	}
	d.byPlace[id] = b
	return map[string]any{"breakpointId": id, "locations": l}, nil
}

func (d *debugger) setBreakpoint(c *Call) (any, error) {
	var in struct {
		At        location `json:"location"`
		Condition string   `json:"condition"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !d.on {
		return nil, errDebugOff
	}
	p := in.At.place()
	id := fmt.Sprintf("%d:%d:%d:%s", byScript, p.Line, p.Column, in.At.Script)
	if d.ids[id] != nil {
		return nil, errBreakpointThere
	}
	at := d.set(id, d.scripts[scriptNumber(in.At.Script)], in.Condition, p)
	if at == nil {
		return nil, errors.New("Could not resolve breakpoint")
	}
	return map[string]any{"breakpointId": id, "actualLocation": at}, nil
}

func (d *debugger) setOnCall(c *Call) (any, error) {
	var in struct {
		Object    string `json:"objectId" need:""`
		Condition string `json:"condition"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	w, o, err := d.s.run.object(in.Object)
	if err != nil {
		return nil, err
	}
	if o.v.Kind() != value.KindFunction {
		return nil, errors.New("Could not find function with given id")
	}
	defer d.h.in(d.h.come(w.page))()
	id, ok := d.onFunction(o.v.Fn(), byEntry, in.Condition)
	if !ok {
		return nil, errBreakpointThere
	}
	return map[string]any{"breakpointId": id}, nil
}

// onFunction sets a breakpoint where fn begins, if that kind of one isn't there.
func (d *debugger) onFunction(fn *value.Function, kind int, condition string) (id string, ok bool) {
	id = fmt.Sprintf("%d:%d", kind, d.h.d.Number(fn))
	if d.ids[id] != nil {
		return id, false
	}
	if b := d.h.d.SetFunctionBreakpoint(fn, condition); b != nil {
		d.keep(id, b)
	}
	return id, true
}

func (d *debugger) setFirst(c *Call) (any, error) {
	var in struct {
		What string `json:"instrumentation"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	id := "8:" + in.What
	if d.first[id] {
		return nil, errors.New("Instrumentation breakpoint is already enabled.")
	}
	d.first[id] = true
	return map[string]any{"breakpointId": id}, nil
}

func (d *debugger) remove(c *Call) (any, error) {
	var in struct {
		ID string `json:"breakpointId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	delete(d.byPlace, in.ID)
	delete(d.first, in.ID)
	d.removeID(in.ID)
	return nil, nil
}

// command is debug(), monitor() and what ends them, in the console.
func (d *debugger) command(w *world, what string, fn *value.Function, condition value.Value) {
	defer d.h.in(d.h.come(w.page))()
	for fn.Bound != nil && fn.Bound.Target.Kind() == value.KindFunction {
		fn = fn.Bound.Target.Fn()
	}
	kind := byDebug
	if strings.HasSuffix(what, "monitor") {
		kind = byMonitor
	}
	if strings.HasPrefix(what, "un") {
		d.removeID(fmt.Sprintf("%d:%d", kind, d.h.d.Number(fn)))
		return
	}
	d.onFunction(fn, kind, condition.ToString())
}

func (d *debugger) removeID(id string) {
	for _, n := range d.ids[id] {
		d.h.removeBreakpoint(n)
		delete(d.names, n)
	}
	delete(d.ids, id)
}

func (d *debugger) possible(c *Call) (any, error) {
	var in struct {
		Start location  `json:"start"`
		End   *location `json:"end"`
		One   bool      `json:"restrictToFunction"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	from := in.Start.place()
	if from.Line < 0 || from.Column < 0 {
		return nil, errors.New("start.lineNumber and start.columnNumber should be >= 0")
	}
	var to *v8.Spot
	if in.End != nil {
		if in.End.Script != in.Start.Script {
			return nil, errors.New("Locations should contain the same scriptId")
		}
		p := in.End.place()
		if to = &p; p.Line < 0 || p.Column < 0 {
			return nil, errors.New("end.lineNumber and end.columnNumber should be >= 0")
		}
	}
	x := d.scripts[scriptNumber(in.Start.Script)]
	if x == nil {
		return nil, errors.New("Script not found")
	}
	type breakLocation struct {
		location
		Type string `json:"type,omitempty"`
	}
	l := []breakLocation{}
	if !x.failed && x.e.d != nil {
		found, _ := x.e.d.Breakable(x.Script, from, to, in.One)
		for _, b := range found[:min(len(found), 1000)] {
			e := breakLocation{location: *locate(x.Script, b.Spot)}
			switch b.Kind {
			case ignition.BreakCall:
				e.Type = "call"
			case ignition.BreakReturn:
				e.Type = "return"
			case ignition.BreakDebugger:
				e.Type = "debuggerStatement"
			}
			l = append(l, e)
		}
	}
	return map[string]any{"locations": l}, nil
}

func (d *debugger) setActive(c *Call) (any, error) {
	var in struct {
		Active bool `json:"active"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if d.active == in.Active {
		return nil, nil
	}
	d.active = in.Active
	if d.h == nil {
		return nil, nil
	}
	if in.Active {
		d.h.activate(1)
		return nil, nil
	}
	d.h.activate(-1)
	if len(d.why) > 0 {
		d.why = nil
		d.h.atNextCall(false)
	}
	return nil, nil
}

func (d *debugger) setSkipAll(c *Call) (any, error) {
	var in struct {
		Skip bool `json:"skip"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	d.skipAll = in.Skip
	return nil, nil
}

func (d *debugger) setPauseOn(c *Call) (any, error) {
	var in struct {
		State string `json:"state"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !slices.Contains([]string{"none", "all", "caught", "uncaught"}, in.State) {
		return nil, errors.New("Unknown pause on exceptions mode: " + in.State)
	}
	d.pauseOn = in.State
	d.exceptions()
	return nil, nil
}

func (d *debugger) exceptions() {
	if d.h != nil {
		d.h.debuggers(func(e *v8.Debugger) {
			e.Caught = d.pauseOn == "all" || d.pauseOn == "caught"
			e.Uncaught = d.pauseOn == "all" || d.pauseOn == "uncaught"
			e.Tune()
		})
	}
}

// --- What is ignored ---

func before(a, b v8.Spot) int {
	switch {
	case a.Before(b):
		return -1
	case b.Before(a):
		return 1
	}
	return 0
}

// within reports whether from and to are in one of the ranges of l, which has their
// beginnings and ends in turn (isWithinOneRange).
func within(l []v8.Spot, from, to v8.Spot) bool {
	i := sort.Search(len(l), func(i int) bool { return before(l[i], from) > 0 })
	j := i + sort.Search(len(l)-i, func(j int) bool { return before(l[i+j], to) >= 0 })
	return i == j && i%2 == 1
}

func (d *debugger) ignores(s *v8.Script, from, to v8.Spot) bool {
	x := d.scripts[s.ID]
	if x == nil {
		return true
	}
	if x.url != "" && d.pattern != nil && finds(d.pattern, x.url) || d.anonymous && x.url == "" {
		return true
	}
	if len(d.contexts) > 0 && d.here() != nil && slices.Contains(d.contexts, d.s.run.unique(d.here())) {
		return true
	}
	return within(d.ranges[s.ID], from, to)
}

func (d *debugger) skips(s *v8.Script, p v8.Spot) bool {
	l := d.skip[s.ID]
	i, same := slices.BinarySearchFunc(l, p, before)
	return i < len(l) && same != (i%2 == 1)
}

func (d *debugger) forget() {
	if d.h != nil {
		d.h.debuggers((*v8.Debugger).ForgetIgnored)
	}
}

func (d *debugger) setPatterns(c *Call) (any, error) {
	var in struct {
		Patterns  []string `json:"patterns"`
		Anonymous bool     `json:"skipAnonymous"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if d.anonymous = in.Anonymous; len(in.Patterns) == 0 {
		d.pattern = nil
		d.forget()
		return nil, nil
	}
	text := "(" + strings.Join(in.Patterns, "|") + ")"
	p, err := jsPattern(text, true)
	if err != nil {
		return nil, fmt.Errorf("Pattern parser error: Uncaught SyntaxError: Invalid regular expression: /%s/: %w", text, err)
	}
	d.pattern = p
	d.forget()
	return nil, nil
}

func (d *debugger) setContexts(c *Call) (any, error) {
	var in struct {
		IDs []string `json:"uniqueIds"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	d.contexts = in.IDs
	d.forget()
	return nil, nil
}

type debugPlace struct {
	Line   int `json:"lineNumber"`
	Column int `json:"columnNumber"`
}

// ordered are the places of l, which have to come one after the other.
func ordered(l []debugPlace) (p []v8.Spot, err error) {
	for _, x := range l {
		switch {
		case x.Line < 0:
			return nil, errors.New("Position missing 'line' or 'line' < 0.")
		case x.Column < 0:
			return nil, errors.New("Position missing 'column' or 'column' < 0.")
		}
		p = append(p, v8.Spot(x))
	}
	for i := 1; i < len(p); i++ {
		if !p[i-1].Before(p[i]) {
			return nil, errors.New("Input positions array is not sorted or contains duplicate values.")
		}
	}
	return p, nil
}

func (d *debugger) setRanges(c *Call) (any, error) {
	var in struct {
		Script    string       `json:"scriptId"`
		Positions []debugPlace `json:"positions"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n := scriptNumber(in.Script)
	if d.scripts[n] == nil {
		return nil, errors.New("No script with passed id.")
	}
	l, err := ordered(in.Positions)
	if err != nil {
		return nil, err
	}
	if d.ranges[n] = l; len(l) == 0 {
		delete(d.ranges, n)
	}
	d.forget()
	return nil, nil
}

type locationRange struct {
	Script string     `json:"scriptId"`
	Start  debugPlace `json:"start"`
	End    debugPlace `json:"end"`
}

// rangesOf is processLocationRanges.
func (d *debugger) rangesOf(l []locationRange) (map[int][]v8.Spot, error) {
	by := map[int][]debugPlace{}
	for _, r := range l {
		n := scriptNumber(r.Script)
		if d.scripts[n] == nil {
			return nil, errors.New("No script with passed id.")
		}
		if _, err := ordered([]debugPlace{r.Start}); err != nil {
			return nil, err
		}
		if _, err := ordered([]debugPlace{r.End}); err != nil {
			return nil, err
		}
		by[n] = append(by[n], r.Start, r.End)
	}
	m := map[int][]v8.Spot{}
	for n, p := range by {
		q, err := ordered(p)
		if err != nil {
			return nil, err
		}
		m[n] = q
	}
	return m, nil
}

// --- Going on ---

func (d *debugger) pause(*Call) (any, error) {
	switch {
	case d.h.first:
		d.h.pauses = true
	case d.h.paused:
	case d.h.running() != nil:
		d.h.running().iso.Ask(v8.AskPause)
	default:
		d.why = append(d.why, because{"other", nil})
		d.h.atNextCall(true)
	}
	return nil, nil
}

// goesOn is what all that let the script go on do first.
func (d *debugger) goesOn() {
	d.here().release("backtrace")
	d.waits = false
}

func (d *debugger) resume(c *Call) (any, error) {
	var in struct {
		End bool `json:"terminateOnResume"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	d.goesOn()
	d.h.goOn(in.End)
	return nil, nil
}

func (d *debugger) stepOver(c *Call) (any, error) {
	var in struct {
		Skip  []locationRange `json:"skipList"`
		Enter []locationRange `json:"enterRanges"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	skip, err := d.rangesOf(in.Skip)
	if err != nil {
		return nil, err
	}
	enter, err := d.rangesOf(in.Enter)
	if err != nil {
		return nil, err
	}
	d.skip, d.enter = skip, enter
	d.goesOn()
	d.h.d.StepNext(v8.StepOver, len(enter) > 0)
	d.h.goOn(false)
	return nil, nil
}

func (d *debugger) stepInto(c *Call) (any, error) {
	var in struct {
		Async bool            `json:"breakOnAsyncCall"`
		Skip  []locationRange `json:"skipList"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	skip, err := d.rangesOf(in.Skip)
	if err != nil {
		return nil, err
	}
	d.skip = skip
	d.goesOn()
	d.h.d.StepNext(v8.StepInto, false)
	d.h.d.StepIntoTask(in.Async)
	d.h.goOn(false)
	return nil, nil
}

func (d *debugger) stepOut(*Call) (any, error) {
	d.skip = nil
	d.goesOn()
	d.h.d.StepNext(v8.StepOut, false)
	d.h.goOn(false)
	return nil, nil
}

func (d *debugger) continueTo(c *Call) (any, error) {
	var in struct {
		At     location `json:"location"`
		Frames string   `json:"targetCallFrames"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	failed := errors.New("Cannot continue to specified location")
	x := d.scripts[scriptNumber(in.At.Script)]
	if x == nil || x.failed || x.e.d == nil {
		return nil, failed
	}
	d.skip = nil
	b := x.e.d.SetBreakpoint(x.Script, in.At.place(), "")
	if b == nil {
		return nil, failed
	}
	d.h.clearTo()
	d.h.toPlace = b
	if in.Frames == "current" {
		if l := d.h.d.Frames(); len(l) > 0 {
			d.h.toFrame = l[0].Call
		}
	}
	d.waits = false
	d.h.goOn(false)
	return nil, nil
}

func (d *debugger) restart(c *Call) (any, error) {
	var in struct {
		Frame string  `json:"callFrameId" need:""`
		Mode  *string `json:"mode"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.Mode == nil {
		return nil, errors.New("Restarting frame without 'mode' not supported")
	}
	if *in.Mode != "StepInto" {
		return nil, &Error{Code: invalidParams, Message: "'StepInto' is the only valid mode"}
	}
	f, _, err := d.frame(in.Frame)
	if err != nil && f == nil && err != errFrame {
		return nil, err
	}
	if err != nil || !f.CanRestart() {
		return nil, errors.New("Restarting frame failed")
	}
	d.skip = nil
	d.goesOn()
	d.h.d.Again(f)
	d.h.goOn(false)
	return map[string]any{"callFrames": []any{}}, nil
}

// --- Frames ---

type debugFrame struct {
	ID         string        `json:"callFrameId"`
	Function   string        `json:"functionName"`
	Start      *location     `json:"functionLocation,omitempty"`
	At         *location     `json:"location"`
	URL        string        `json:"url"`
	Scopes     []debugScope  `json:"scopeChain"`
	This       *RemoteObject `json:"this"`
	Returns    *RemoteObject `json:"returnValue,omitempty"`
	CanRestart bool          `json:"canBeRestarted"`
}

type debugScope struct {
	Type   string        `json:"type"`
	Object *RemoteObject `json:"object"`
	Name   string        `json:"name,omitempty"`
	Start  *location     `json:"startLocation,omitempty"`
	End    *location     `json:"endLocation,omitempty"`
	Empty  string        `json:"emptyReason,omitempty"`
}

// worldOf is where f runs: in the frame that has stopped, or in another one that has called it.
func (d *debugger) worldOf(f *v8.DebugFrame) *world {
	is := func(w *world) bool { return w.page.Runtime != nil && w.page.Runtime.V8() == f.Of }
	if is(d.w) {
		return d.s.run.madeIn(d.w, f.Realm())
	}
	for _, w := range d.s.run.frames {
		if is(w) {
			return d.s.run.madeIn(w, f.Realm())
		}
	}
	return nil
}

func (d *debugger) scopes(f *v8.DebugFrame) ([]debugScope, error) {
	l, w := []debugScope{}, d.worldOf(f)
	for _, s := range f.Scopes(w.in) {
		o, err := w.remote(s.Object, "backtrace", idOnly)
		if err != nil {
			return nil, err
		}
		x := debugScope{Type: s.Type, Object: o, Name: s.Name}
		if s.Placed {
			x.Start, x.End = locate(s.Script, s.From), locate(s.Script, s.To)
		}
		if s.Empty {
			x.Empty = "no-variables"
		} else if s.Gone {
			x.Empty = "all-unavailable"
		}
		l = append(l, x)
	}
	return l, nil
}

func (d *debugger) frames() []debugFrame {
	l := []debugFrame{}
	for i, f := range d.h.d.Frames() {
		w := d.worldOf(f)
		x := debugFrame{Function: f.Name(), At: locate(f.Script, v8.Spot{Line: f.Line, Column: f.Column}), CanRestart: f.CanRestart()}
		x.Start = locate(f.Script, f.Start())
		if w == nil { // of a page in a frame that has gone
			x.ID, x.Scopes, x.This = fmt.Sprintf("1.0.%d", i), []debugScope{}, &RemoteObject{Type: "undefined"}
			l = append(l, x)
			continue
		}
		x.ID = fmt.Sprintf("1.%d.%d", w.id, i)
		var err error
		if x.Scopes, err = d.scopes(f); err != nil {
			return []debugFrame{}
		}
		if x.This, err = w.remote(f.This(), "backtrace", idOnly); err != nil {
			return []debugFrame{}
		}
		if v, ok := f.Returns(); ok {
			x.Returns, _ = w.remote(v, "backtrace", idOnly)
		}
		l = append(l, x)
	}
	return l
}

// stopped tells of a pause; nil is one that was there before (didPause).
func (d *debugger) stopped(p *v8.Pause) {
	d.skip, d.enter = nil, nil
	var why []because
	other := p == nil
	hit := []string{}
	if p != nil {
		switch {
		case p.Why&v8.ForAssert != 0:
			why = append(why, because{"assert", nil})
		case p.Why&(v8.ForException|v8.ForRejection) != 0:
			b := because{"exception", nil}
			if p.Why&v8.ForRejection != 0 {
				b.reason = "promiseRejection"
			}
			if o, err := d.here().remote(p.Exception, "backtrace", idOnly); err == nil {
				b.data = struct {
					*RemoteObject
					Uncaught bool `json:"uncaught"`
				}{o, p.Uncaught}
			}
			why = append(why, b)
		}
		if p.Why&v8.ForStep != 0 {
			why = append(why, because{"step", nil})
		}
		other = p.Why&(v8.ForStatement|v8.ForAsked) != 0
		for _, n := range p.Hit {
			id, ok := d.names[n]
			if !ok {
				continue
			}
			hit = append(hit, id)
			if strings.HasPrefix(id, strconv.Itoa(byDebug)+":") {
				why = append(why, because{"debugCommand", nil})
			} else {
				other = true
			}
		}
	}
	why = append(why, d.why...)
	d.why = nil
	if other && !slices.ContainsFunc(why, func(b because) bool { return b.reason == "other" && b.data == nil }) {
		why = append(why, because{"other", nil})
	}
	e := map[string]any{"reason": "other", "hitBreakpoints": hit}
	switch {
	case len(why) == 1:
		if e["reason"] = why[0].reason; why[0].data != nil {
			e["data"] = why[0].data
		}
	case len(why) > 1:
		type reason struct {
			Reason string `json:"reason"`
			Data   any    `json:"auxData,omitempty"`
		}
		var l []reason
		for _, b := range why {
			l = append(l, reason{b.reason, b.data})
		}
		e["reason"], e["data"] = "ambiguous", map[string]any{"reasons": l}
	}
	d.told(e)
}

func (d *debugger) told(e map[string]any) {
	rt := d.here().page.Runtime
	if c := rt.V8().CurrentChain(); c != nil {
		if c.Away() != "" {
			e["asyncStackTraceId"] = stackID{strconv.Itoa(c.ID()), c.Away()}
		} else {
			e["asyncStackTrace"] = ledBy(rt, c, rt.V8().ChainDepth()-1)
		}
	}
	d.here().page.Runtime.Mute(func() { e["callFrames"] = d.frames() })
	d.s.Event("Debugger.paused", e)
}

// begins tells of a script that is about to run (didPauseOnInstrumentation).
func (d *debugger) begins(id int) {
	e := map[string]any{"reason": "other", "hitBreakpoints": []string{}}
	if l := d.h.d.Frames(); d.names[id] != "" && len(l) > 0 {
		d.waits = true
		e["reason"] = "instrumentation"
		if x := d.scripts[l[0].Script.ID]; x != nil {
			data := map[string]any{"scriptId": strconv.Itoa(x.ID), "url": x.url}
			if x.sourceMap != "" {
				data["sourceMapURL"] = x.sourceMap
			}
			e["data"] = data
		}
	}
	d.told(e)
}

var errFrame = errors.New("Could not find call frame with given id")

// frame finds the one with an id.
func (d *debugger) frame(id string) (*v8.DebugFrame, int, error) {
	l := strings.Split(id, ".")
	n := make([]int, 3)
	if len(l) != 3 {
		return nil, 0, errors.New("Invalid call frame id")
	}
	for i, x := range l {
		var err error
		if n[i], err = strconv.Atoi(x); err != nil {
			return nil, 0, errors.New("Invalid call frame id")
		}
	}
	none := errors.New("Cannot find context with specified id")
	if n[0] != 1 || n[1] == 0 {
		return nil, 0, none
	}
	f := d.h.d.Frames()
	if n[1] != d.here().id && (n[2] < 0 || n[2] >= len(f)) {
		return nil, 0, none
	}
	if n[2] < 0 || n[2] >= len(f) {
		return nil, 0, errFrame
	}
	if w := d.worldOf(f[n[2]]); w == nil || w.id != n[1] {
		return nil, 0, none
	}
	return f[n[2]], n[2], nil
}

func (d *debugger) scopeChain(c *Call) (any, error) {
	var in struct {
		Frame string `json:"callFrameId" need:""`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	f, _, err := d.frame(in.Frame)
	if err != nil {
		return nil, err
	}
	l, err := d.scopes(f)
	if err != nil {
		return nil, err
	}
	return map[string]any{"scopeChain": l}, nil
}

func (d *debugger) evaluate(c *Call) (result any, err error) {
	var in struct {
		how
		Frame      string   `json:"callFrameId" need:""`
		Expression source   `json:"expression" need:""`
		Timeout    *float64 `json:"timeout"`
		Scope      *int     `json:"scopeNumber"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	f, _, err := d.frame(in.Frame)
	if err != nil {
		return nil, err
	}
	w := d.worldOf(f)
	var at *v8.FrameScope
	if in.Scope != nil {
		l := f.Scopes(w.in)
		if *in.Scope < 0 || *in.Scope >= len(l) {
			return nil, errors.New("Could not find scope with given number")
		}
		if *in.Scope > 0 {
			at = &l[*in.Scope]
		}
	}
	var v value.Value
	var failed error
	e := w.do(in.Silent || in.Pure, limitOf(in.Timeout), func(ctx context.Context) {
		w.page.EvalAsPage()
		if in.API {
			defer d.s.run.lend(ctx, w)()
		}
		if in.Pure {
			v, failed = w.in.Purely(func() (value.Value, error) { return f.EvalIn(ctx, string(in.Expression), at, nil) })
			return
		}
		v, failed = f.EvalIn(ctx, string(in.Expression), at, nil)
	}, func() {
		show := d.s.run.wrapped
		if in.Pure {
			show = d.s.run.wrappedPure
		}
		result, err = show(w, v, failed, in.group(), wrapAs(in.ByValue, in.Preview))
	})
	if e != nil {
		return nil, e
	}
	return result, err
}

func (d *debugger) setVariable(c *Call) (any, error) {
	var in struct {
		Scope int          `json:"scopeNumber"`
		Name  string       `json:"variableName"`
		Value callArgument `json:"newValue"`
		Frame string       `json:"callFrameId" need:""`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	f, _, err := d.frame(in.Frame)
	if err != nil {
		return nil, err
	}
	done, w := false, d.worldOf(f)
	w.page.Runtime.Do(false, 0, func(ctx context.Context) {
		var v value.Value
		if v, err = d.s.run.argument(ctx, w, in.Value); err != nil {
			return
		}
		l := f.Scopes(w.in)
		if in.Scope < 0 || in.Scope >= len(l) {
			err = errors.New("Could not find scope with given number")
			return
		}
		done = l[in.Scope].Set(ctx, in.Name, v)
	})
	if err == nil && !done {
		err = &Error{Code: internalError, Message: "Internal error"}
	}
	return nil, err
}

func (d *debugger) setReturn(c *Call) (any, error) {
	var in struct {
		Value callArgument `json:"newValue"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	l := d.h.d.Frames()
	if len(l) == 0 {
		return nil, errors.New("Could not find top call frame")
	}
	if !l[0].AtReturn() {
		return nil, errors.New("Could not update return value at non-return position")
	}
	var err error
	d.here().page.Runtime.Do(false, 0, func(ctx context.Context) {
		var v value.Value
		if v, err = d.s.run.argument(ctx, d.here(), in.Value); err == nil {
			l[0].SetReturn(v)
		}
	})
	return nil, err
}

func (d *debugger) stackTrace(c *Call) (any, error) {
	var in struct {
		ID stackID `json:"stackTraceId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n, err := strconv.ParseInt(in.ID.ID, 10, 64)
	if a, b := int64(0), int64(0); in.ID.Debugger != "" && err == nil {
		_, err = fmt.Sscanf(in.ID.Debugger, "%d.%d", &a, &b)
	}
	if err != nil || n == 0 {
		return nil, errors.New("Invalid stack trace id")
	}
	if h := d.s.shared.Load(); h != nil && (in.ID.Debugger == "" || in.ID.Debugger == d.id()) {
		for _, e := range h.all() {
			if c := e.iso.Chain(int(n)); c != nil {
				return map[string]any{"stackTrace": ledBy(e.page.Runtime, c, e.iso.ChainDepth())}, nil
			}
		}
	}
	return nil, errors.New("Stack trace with given id is not found")
}

func (d *debugger) setDepth(c *Call) (any, error) {
	var in struct {
		Most int `json:"maxDepth"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !d.on && !d.s.run.on {
		return nil, errDebugOff
	}
	d.depth = in.Most
	if h := d.s.shared.Load(); h != nil {
		h.chain()
	}
	return nil, nil
}
