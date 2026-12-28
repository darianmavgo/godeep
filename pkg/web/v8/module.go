package v8

import (
	"slices"
	"strings"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// ModuleHost finds and loads the modules that a script or module asks for.
type ModuleHost interface {
	// ResolveModule returns the URL that specifier means in the code at
	// referrer.
	ResolveModule(referrer, specifier string) (string, error)
	// LoadModule returns the source text at url. kind is the type attribute of
	// the import, "" for JavaScript.
	LoadModule(ctx Ctx, url, kind string) (string, error)
	// CheckAttribute returns the error for an import attribute that is not
	// supported, if there is one.
	CheckAttribute(key, value string) error
	// InitImportMeta fills in import.meta of the module at url.
	InitImportMeta(url string, meta *value.Object)
}

// SheetMaker is a ModuleHost with modules of the type "css", whose default export
// is the style sheet that MakeSheet makes of the text.
type SheetMaker interface {
	MakeSheet(ctx Ctx, text, url string) (V, error)
}

// Preparer is a ModuleHost that can get a module and all it imports while other
// scripts run. referrer is the script that asks. It calls ready in a task of its own when LoadModule has them, or
// the error. It returns false if LoadModule needs no preparation.
type Preparer interface {
	PrepareModule(referrer, url, kind string, ready func(Ctx)) bool
}

type moduleStatus uint8

const (
	modUnlinked moduleStatus = iota
	modLinking
	modLinked
	modEvaluating
	modEvaluatingAsync
	modEvaluated
)

// module is a Cyclic Module Record of the specification, or, without prog, a
// synthetic one that only has a default export.
type module struct {
	iso    *Isolate
	url    string
	prog   *ast.Program
	code   *ignition.ModuleCode
	deps   []*module // by request
	loaded bool
	status moduleStatus
	env    *value.Env // of the lexical declarations and imports; its parent has the vars
	ns     *value.Object
	lazy   *value.Object // namespace for import defer
	err    error         // of evaluation

	// Evaluation of the graph.
	index, ancestor int
	cycleRoot       *module
	async           bool // has top-level await
	order           int  // when it became async, for asyncParents to run in order; 0: not yet
	pending         int  // async dependencies
	parents         []*module
	promise         *value.Object // of the evaluation of a cycle root
	resolve, reject func(Ctx, V)
}

// binding is the result of ResolveExport.
type binding struct {
	m    *module
	name string // local variable; "" for the namespace
}

// EvalModule runs src as the module at url, with all it imports. The promise
// it returns settles when the module, which may await at its top level, is done.
func (iso *Isolate) EvalModule(ctx Ctx, src, url string) (p V, err error) {
	return iso.EvalModuleAt(ctx, src, url, url, 0, 0)
}

// EvalModuleAt is EvalModule for a module that begins in its document after line lines and,
// in the line it begins in, col UTF-16 units. file is what its places are said to be in.
func (iso *Isolate) EvalModuleAt(ctx Ctx, src, url, file string, line, col int) (p V, err error) {
	defer iso.contain(iso.depth, &err)
	defer iso.use(ctx)()
	m, err := iso.parseModule(src, url, file, line, col)
	if err != nil {
		return V{}, err
	}
	if strings.Contains(url, ":") { // else the name of an inline script
		if iso.modules == nil {
			iso.modules = map[string]*module{}
		}
		if old := iso.modules[url]; old != nil {
			m = old
		} else {
			iso.modules[url] = m
		}
	}
	return iso.runModule(ctx, m)
}

func (iso *Isolate) runModule(ctx Ctx, m *module) (V, error) {
	if err := iso.loadGraph(ctx, m); err != nil {
		return V{}, err
	}
	if err := m.link(ctx); err != nil {
		return V{}, err
	}
	return m.evaluate(ctx), nil
}

func (iso *Isolate) parseModule(src, url, file string, line, col int) (*module, error) {
	prog, code, err := iso.compileModule(src, file, line, col)
	if err != nil {
		return nil, err
	}
	m := &module{iso: iso, url: url, prog: prog, code: code, async: prog.Module.Async}
	iso.adopt(m.code.Init)
	iso.adopt(m.code.Body)
	iso.remember(len(src), m.code.Init, m.code.Body)
	m.env = value.NewEnv(value.NewEnv(nil, m.code.Vars), m.code.Lex)
	return m, nil
}

// compileModule compiles src, unless iso.ScriptCache has it. While coverage runs, that is
// left out: only what is compiled for it counts its blocks.
func (iso *Isolate) compileModule(src, url string, line, col int) (*ast.Program, *ignition.ModuleCode, error) {
	var key scriptCacheKey
	cached := iso.ScriptCache.eligible(len(src)) && !iso.internal && iso.cfg.cover == nil
	if cached {
		key = makeScriptCacheKey(src, url, line, col, iso.experimentalRegexp, false)
		key.module = true
		if e, ok := iso.ScriptCache.find(key); ok {
			return e.module.prog, e.module.code.Copy(), nil
		}
	}
	prog, err := ast.ParseModuleWith(src, iso.parseOptions())
	if err != nil {
		if se, ok := err.(*ast.SyntaxError); ok {
			if se.Line == 1 {
				se.Col += col
			}
			se.Line += line
		}
		return nil, nil, iso.syntaxErrorIn(err, url, iso.mistaken(src, url, line, col, true))
	}
	code := ignition.CompileModule(prog, url)
	code.Body.Src().AtLine, code.Body.Src().AtCol, code.Body.Src().Opts = line, col, iso.parseOptions()
	prog.Body, prog.Fn.Funcs = nil, nil
	if cached {
		m := &sharedModule{prog, ignition.ShareModule(code)}
		iso.ScriptCache.keep(scriptCacheEntry{key: key, module: m, size: int64(len(src))})
		code = m.code.Copy()
	}
	return prog, code, nil
}

// synthetic makes a module whose default export is v.
func (iso *Isolate) synthetic(url string, v V) *module {
	info := &value.ScopeInfo{Names: []string{"*default*"}, Consts: []uint8{1}, Holes: []bool{false}, Lex: []bool{true}}
	m := &module{iso: iso, url: url, loaded: true, status: modEvaluated, env: value.NewEnv(nil, info)}
	m.env.Slots[0] = v
	m.cycleRoot = m
	return m
}

// load returns the module that specifier means at referrer.
func (iso *Isolate) load(ctx Ctx, referrer, specifier, kind string) (*module, error) {
	if iso.ModuleHost == nil {
		return nil, iso.typeError("Failed to resolve module specifier '%s'", specifier)
	}
	url, err := iso.ModuleHost.ResolveModule(referrer, specifier)
	if err != nil {
		return nil, iso.hostError(err)
	}
	key := url
	if kind != "" {
		key += "\x00" + kind
	}
	if m := iso.modules[key]; m != nil {
		return m, nil
	}
	src, err := iso.ModuleHost.LoadModule(ctx, url, kind)
	if err != nil {
		return nil, iso.hostError(err)
	}
	var m *module
	switch kind {
	case "json":
		v, _, err := iso.parseJSON(ctx, src, false)
		if err != nil {
			return nil, err
		}
		m = iso.synthetic(url, v)
	case "css":
		maker, ok := iso.ModuleHost.(SheetMaker)
		if !ok {
			return nil, iso.typeError("\"css\" is not a valid module type.")
		}
		v, err := maker.MakeSheet(ctx, src, url)
		if err != nil {
			return nil, err
		}
		m = iso.synthetic(url, v)
	case "text":
		m = iso.synthetic(url, str(src))
	default:
		if m, err = iso.parseModule(src, url, url, 0, 0); err != nil {
			return nil, err
		}
	}
	if iso.modules == nil {
		iso.modules = map[string]*module{}
	}
	iso.modules[key] = m
	return m, nil
}

func (iso *Isolate) checkAttributes(l []ast.Attribute) error {
	for _, a := range l {
		if iso.ModuleHost == nil {
			return nil
		}
		if err := iso.ModuleHost.CheckAttribute(a.Key, a.Value); err != nil {
			return iso.hostError(err)
		}
	}
	return nil
}

// hostError makes an error of the embedder a TypeError, unless it is a
// JavaScript exception or the end of the task.
func (iso *Isolate) hostError(err error) error {
	if _, ok := err.(*ignition.JSException); ok || iso.ctx.Err() != nil {
		return err
	}
	return iso.typeError("%s", err.Error())
}

// loadGraph loads everything that m imports, directly or not.
func (iso *Isolate) loadGraph(ctx Ctx, m *module) error {
	todo := []*module{m}
	for len(todo) > 0 {
		m := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if m.loaded {
			continue
		}
		deps := make([]*module, len(m.prog.Module.Requests))
		for i, r := range m.prog.Module.Requests {
			if err := iso.checkAttributes(r.Attributes); err != nil {
				return err
			}
			d, err := iso.load(ctx, m.url, r.Specifier, r.Type)
			if err != nil {
				return err
			}
			deps[i] = d
		}
		m.deps, m.loaded = deps, true
		for _, d := range slices.Backward(deps) {
			todo = append(todo, d)
		}
	}
	return nil
}

// --- Linking ---

// slot returns the variable name of m's top level.
func (m *module) slot(name string) *V {
	for e := m.env; e != nil; e = e.Parent {
		for i, n := range e.Info.Names {
			if n == name {
				return &e.Slots[i]
			}
		}
	}
	return nil
}

func (m *module) exportedNames(seen map[*module]bool) []string {
	if m.prog == nil {
		return []string{"default"}
	}
	if seen[m] {
		return nil
	}
	seen[m] = true
	var out []string
	for _, e := range m.prog.Module.Exports {
		if e.Name != "" && !slices.Contains(out, e.Name) {
			out = append(out, e.Name)
		}
		if e.Name != "" {
			continue
		}
		for _, n := range m.deps[e.Request].exportedNames(seen) {
			if n != "default" && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

type exportKey struct {
	m    *module
	name string
}

// exportRef is where something of another module is named, for messages.
type exportRef struct {
	m    *module // that names it
	req  int     // the request there that it is of
	name string
	pos  int
}

func (r exportRef) fail(format string) error { return r.failed(format, r.specifier(), r.name) }

func (r exportRef) specifier() string { return r.m.prog.Module.Requests[r.req].Specifier }

func (r exportRef) failed(format string, a ...any) error {
	err := ignition.Throw(r.m.iso, "SyntaxError", format, a...)
	if je, ok := err.(*ignition.JSException); ok {
		line, col := r.m.code.Body.Src().Line(r.pos)
		je.At = &ignition.Place{Script: r.m.url, Line: line, Col: col}
	}
	return err
}

// resolveExport finds the variable that r is. If there is none the result is
// an error, or nil for something that export * need not have.
func (r exportRef) resolve(seen map[exportKey]bool, must bool) (*binding, error) {
	b, err := r.m.deps[r.req].resolveExport(r, seen, must)
	if b == nil && err == nil && must {
		err = r.fail("The requested module '%s' does not provide an export named '%s'")
	}
	return b, err
}

func (m *module) resolveExport(from exportRef, seen map[exportKey]bool, must bool) (*binding, error) {
	name := from.name
	if m.prog == nil {
		if name == "default" {
			return &binding{m: m, name: "*default*"}, nil
		}
		return nil, nil
	}
	k := exportKey{m, name}
	if seen[k] {
		if must {
			return nil, from.failed("Detected cycle while resolving name '%s' in '%s'", name, from.specifier())
		}
		return nil, nil
	}
	seen[k] = true
	mod := m.prog.Module
	for _, e := range mod.Exports {
		if e.Name != name {
			continue
		}
		if e.Request >= 0 {
			if e.Import == "" {
				return &binding{m: m.deps[e.Request]}, nil
			}
			return exportRef{m, e.Request, e.Import, e.Pos}.resolve(seen, must)
		}
		for _, i := range mod.Imports {
			if i.Local.Name == e.Local && i.Name != "" {
				return exportRef{m, i.Request, i.Name, i.Pos}.resolve(seen, must)
			} else if i.Local.Name == e.Local && !mod.Requests[i.Request].Defer {
				return &binding{m: m.deps[i.Request]}, nil
			}
		}
		return &binding{m: m, name: e.Local}, nil
	}
	if name == "default" {
		return nil, nil
	}
	var star *binding
	for _, e := range mod.Exports {
		if e.Name != "" {
			continue
		}
		b, err := exportRef{m, e.Request, name, e.Pos}.resolve(seen, false)
		if err != nil {
			return nil, err
		}
		if b == nil {
			continue
		}
		if star == nil {
			star = b
		} else if star.m != b.m || star.name != b.name {
			if from.m == nil {
				return nil, nil // a namespace leaves it out
			}
			return nil, from.fail("The requested module '%s' contains conflicting star exports for name '%s'")
		}
	}
	return star, nil
}

func (m *module) link(ctx Ctx) error {
	var done []*module
	err := m.linkInner(ctx, &done)
	for _, d := range done {
		if err != nil {
			d.status = modUnlinked
		} else {
			d.status = modLinked
		}
	}
	return err
}

func (m *module) linkInner(ctx Ctx, done *[]*module) error {
	if m.status != modUnlinked {
		return nil
	}
	if err := m.iso.Descend(); err != nil {
		return err
	}
	defer m.iso.Ascend()
	m.status = modLinking
	*done = append(*done, m)
	for _, d := range m.deps {
		if err := d.linkInner(ctx, done); err != nil {
			return err
		}
	}
	mod := m.prog.Module
	for _, i := range mod.Imports {
		s := m.slot(i.Local.Name)
		if i.Name == "" {
			*s = value.FromObject(m.deps[i.Request].namespace(mod.Requests[i.Request].Defer))
			continue
		}
		b, err := exportRef{m, i.Request, i.Name, i.Pos}.resolve(map[exportKey]bool{}, true)
		if err != nil {
			return err
		}
		if b.name == "" {
			*s = value.FromObject(b.m.namespace(false))
		} else {
			*s = value.Ref(b.m.slot(b.name))
		}
	}
	for _, e := range mod.Exports {
		if e.Request >= 0 && e.Name != "" && e.Import != "" {
			if _, err := (exportRef{m, e.Request, e.Import, e.Pos}).resolve(map[exportKey]bool{{m, e.Name}: true}, true); err != nil {
				return err
			}
		}
	}
	_, err := ignition.Run(ctx, m.iso, ignition.NewClosure(m.code.Init, m.env), V{}, nil)
	if err != nil {
		return err
	}
	// V8 creates the module body's generator while linking. The stack check
	// at that entry fails when the body's registers do not fit, so a later
	// importer never sees a half-linked cycle.
	if m.code != nil && m.code.Body != nil {
		fn := ignition.NewClosure(m.code.Body, m.env)
		if err := m.iso.room(m.iso.frameCost(fn, nil)); err != nil {
			return err
		}
	}
	return nil
}

// namespace returns the module's namespace object; the deferred one runs the
// module when it is first used.
func (m *module) namespace(deferred bool) *value.Object {
	p := &m.ns
	if deferred {
		p = &m.lazy
	}
	if *p != nil {
		return *p
	}
	o := m.iso.newObj(nil)
	*p = o
	n := &value.Namespace{Vars: map[string]*V{}}
	for _, name := range m.exportedNames(map[*module]bool{}) {
		if deferred && name == "then" {
			continue // or a promise would run the module to ask for it
		}
		b, err := m.resolveExport(exportRef{name: name}, map[exportKey]bool{}, false)
		if b == nil || err != nil {
			continue
		}
		v := &V{}
		if b.name == "" {
			*v = value.FromObject(b.m.namespace(false))
		} else {
			v = b.m.slot(b.name)
		}
		n.Names = append(n.Names, name)
		n.Vars[name] = v
	}
	slices.SortFunc(n.Names, value.CompareUTF16)
	tag := "Module"
	if deferred {
		tag = "Deferred Module"
		n.Deferred = true
		n.Ready = func() error { return m.runDeferred(n) }
	}
	o.Data, o.Exotic, o.NoExt = n, true, false
	o.Define(value.SymToStringTag.Key, str(tag), 0)
	o.NoExt = true
	return o
}

// --- Evaluation ---

// evaluation is one run of Evaluate over a graph.
type evaluation struct {
	stack []*module
	index int
}

func (m *module) evaluate(ctx Ctx) V {
	if m.status == modEvaluatingAsync || m.status == modEvaluated {
		if m.cycleRoot != nil {
			m = m.cycleRoot
		}
	}
	if m.promise != nil {
		return value.FromObject(m.promise)
	}
	iso := m.iso
	m.promise = iso.newPromise()
	m.resolve, m.reject = iso.resolvers(m.promise)
	e := &evaluation{}
	if err := e.inner(ctx, m); err != nil {
		// A stack overflow at the entry check happens before the module is
		// pushed, so the error still has to be recorded on the module.
		if m.err == nil {
			m.err, m.status, m.cycleRoot = err, modEvaluated, m
		}
		for _, x := range e.stack {
			x.status, x.err, x.cycleRoot = modEvaluated, err, x
		}
		m.settle(ctx, err)
	} else if m.order == 0 || m.status == modEvaluated { // the latter: as a part of an earlier graph
		m.settle(ctx, m.err)
	}
	return value.FromObject(m.promise)
}

func (m *module) settle(ctx Ctx, err error) {
	if m.promise == nil {
		return
	}
	if err == nil {
		m.resolve(ctx, V{})
	} else if e, ok := ignition.ToException(ctx, m.iso, err); ok {
		m.reject(ctx, e)
	}
}

func (e *evaluation) inner(ctx Ctx, m *module) error {
	switch m.status {
	case modEvaluatingAsync, modEvaluated:
		return m.err
	case modEvaluating:
		return nil
	}
	if err := m.iso.Descend(); err != nil {
		return err
	}
	defer m.iso.Ascend()
	m.status = modEvaluating
	m.index, m.ancestor = e.index, e.index
	m.pending = 0
	e.index++
	e.stack = append(e.stack, m)
	var list []*module
	for i, d := range m.deps {
		if m.prog.Module.Requests[i].Defer {
			// Only what must be awaited runs early.
			list = d.asyncParts(list, map[*module]bool{})
		} else if !slices.Contains(list, d) {
			list = append(list, d)
		}
	}
	for _, d := range list {
		if err := e.inner(ctx, d); err != nil {
			return err
		}
		if d.status == modEvaluating {
			m.ancestor = min(m.ancestor, d.ancestor)
		} else {
			if d.cycleRoot != nil {
				d = d.cycleRoot
			}
			if d.err != nil {
				return d.err
			}
		}
		if d.order > 0 && d.status != modEvaluated {
			m.pending++
			d.parents = append(d.parents, m)
		}
	}
	if m.pending > 0 || m.async {
		m.iso.asyncModules++
		m.order = m.iso.asyncModules
		if m.pending == 0 {
			m.runAsync(ctx)
		}
	} else if err := m.run(ctx); err != nil {
		return err
	}
	if m.ancestor == m.index {
		for {
			x := e.stack[len(e.stack)-1]
			e.stack = e.stack[:len(e.stack)-1]
			if x.order == 0 {
				x.status = modEvaluated
			} else if x.status == modEvaluating {
				x.status = modEvaluatingAsync
			}
			x.cycleRoot = m
			if x == m {
				break
			}
		}
	}
	return nil
}

// asyncParts lists the modules under m, itself included, with a top-level
// await, and the cycles that are still waiting for one.
func (m *module) asyncParts(l []*module, seen map[*module]bool) []*module {
	if seen[m] || m.status == modEvaluating {
		return l
	}
	seen[m] = true
	if m.status == modEvaluatingAsync || m.status == modEvaluated {
		if r := m.cycleRoot; r != nil && r.status == modEvaluatingAsync && !slices.Contains(l, r) {
			l = append(l, r)
		}
		return l
	}
	if m.async {
		if !slices.Contains(l, m) {
			l = append(l, m)
		}
		return l
	}
	for _, d := range m.deps {
		l = d.asyncParts(l, seen)
	}
	return l
}

// run executes the body of a module without top-level await.
func (m *module) run(ctx Ctx) error {
	_, err := m.iso.Call(ctx, value.FromFunc(ignition.NewClosure(m.code.Body, m.env)), V{}, nil)
	return err
}

func (m *module) runAsync(ctx Ctx) {
	p, err := m.iso.Call(ctx, value.FromFunc(ignition.NewClosure(m.code.Body, m.env)), V{}, nil)
	if err != nil {
		m.failed(ctx, err)
		return
	}
	m.iso.react(p.Obj().PromiseData(), func(ctx Ctx, s value.PromiseState, v V) {
		if s == value.PromiseRejected {
			m.failed(ctx, &ignition.JSException{Val: v})
		} else {
			m.finished(ctx)
		}
	})
}

// ready collects the modules that only waited for m.
func (m *module) ready(l []*module) []*module {
	for _, p := range m.parents {
		if slices.Contains(l, p) || p.cycleRoot != nil && p.cycleRoot.err != nil {
			continue
		}
		if p.pending--; p.pending == 0 {
			l = append(l, p)
			if !p.async {
				l = p.ready(l)
			}
		}
	}
	return l
}

// finished is AsyncModuleExecutionFulfilled.
func (m *module) finished(ctx Ctx) {
	if m.status == modEvaluated {
		return
	}
	m.status = modEvaluated
	m.settle(ctx, nil)
	l := m.ready(nil)
	slices.SortFunc(l, func(a, b *module) int { return a.order - b.order })
	for _, x := range l {
		if x.status == modEvaluated {
			continue
		}
		if x.async {
			x.runAsync(ctx)
		} else if err := x.run(ctx); err != nil {
			x.failed(ctx, err)
		} else {
			x.status = modEvaluated
			x.settle(ctx, nil)
		}
	}
}

// failed is AsyncModuleExecutionRejected.
func (m *module) failed(ctx Ctx, err error) {
	if m.status == modEvaluated {
		return
	}
	m.err, m.status = err, modEvaluated
	m.settle(ctx, err)
	for _, p := range m.parents {
		p.failed(ctx, err)
	}
}

// runDeferred evaluates a deferred module, now, because its namespace is used.
func (m *module) runDeferred(n *value.Namespace) error {
	if root := m.cycleRoot; m.status == modEvaluated && (root == nil || root.status == modEvaluated) {
		err := m.err
		if err == nil && root != nil {
			err = root.err
		}
		if err == nil {
			n.Ready = nil
		}
		return err
	}
	if !m.readyForSync(map[*module]bool{}) {
		return m.iso.typeError("Cannot access a deferred module namespace while the module is being evaluated")
	}
	ctx := m.iso.curCtx()
	m.evaluate(ctx)
	if m.promise != nil {
		m.promise.PromiseData().Handled = true
	}
	if m.err == nil {
		n.Ready = nil
	}
	return m.err
}

func (m *module) readyForSync(seen map[*module]bool) bool {
	if seen[m] {
		return true
	}
	seen[m] = true
	if m.status == modEvaluated {
		return m.cycleRoot == nil || m.cycleRoot.status == modEvaluated
	}
	if m.status == modEvaluating || m.status == modEvaluatingAsync || m.async {
		return false
	}
	for _, d := range m.deps {
		if !d.readyForSync(seen) {
			return false
		}
	}
	return true
}

// --- import() and import.meta ---

// Import implements ignition.Host: import(spec, options) in code from src.
func (iso *Isolate) Import(ctx Ctx, spec, options V, deferred bool, src *ignition.Source) (V, error) {
	o := iso.newPromise()
	res, rej := iso.resolvers(o)
	fail := func(ctx Ctx, err error) error {
		e, ok := ignition.ToException(ctx, iso, err)
		if !ok {
			return err
		}
		rej(ctx, e)
		return nil
	}
	s, err := ignition.ToStr(ctx, iso, spec)
	kind := ""
	if err == nil {
		kind, err = iso.importType(ctx, options)
	}
	if err != nil {
		return value.FromObject(o), fail(ctx, err)
	}
	run := func(ctx Ctx) {
		m, err := iso.load(ctx, src.Name, s, kind)
		if err == nil {
			err = iso.loadGraph(ctx, m)
		}
		if err == nil {
			err = m.link(ctx)
		}
		if err != nil {
			_ = fail(ctx, err)
			return
		}
		if deferred {
			// Only what must be awaited runs now.
			parts := m.asyncParts(nil, map[*module]bool{})
			left := len(parts)
			if left == 0 {
				res(ctx, value.FromObject(m.namespace(true)))
			}
			for _, x := range parts {
				iso.react(x.evaluate(ctx).Obj().PromiseData(), func(ctx Ctx, st value.PromiseState, v V) {
					if left--; st == value.PromiseRejected {
						rej(ctx, v)
					} else if left == 0 {
						res(ctx, value.FromObject(m.namespace(true)))
					}
				})
			}
			return
		}
		p := m.evaluate(ctx)
		iso.react(p.Obj().PromiseData(), func(ctx Ctx, st value.PromiseState, v V) {
			if st == value.PromiseRejected {
				rej(ctx, v)
			} else {
				res(ctx, value.FromObject(m.namespace(false)))
			}
		})
	}
	if !iso.prepare(src.Name, s, kind, run) {
		iso.EnqueueMicrotask(run)
	}
	return value.FromObject(o), nil
}

// prepare has the host get the module that specifier means at referrer, and runs
// then after that. It returns false if there is nothing to wait for.
func (iso *Isolate) prepare(referrer, specifier, kind string, then func(Ctx)) bool {
	h, ok := iso.ModuleHost.(Preparer)
	if !ok {
		return false
	}
	url, err := iso.ModuleHost.ResolveModule(referrer, specifier)
	if err != nil {
		return false
	}
	key := url
	if kind != "" {
		key += "\x00" + kind
	}
	if m := iso.modules[key]; m != nil && m.status != modUnlinked {
		return false
	}
	return h.PrepareModule(referrer, url, kind, func(Ctx) { iso.EnqueueMicrotask(then) })
}

// importType reads the type out of the options of import().
func (iso *Isolate) importType(ctx Ctx, options V) (string, error) {
	if options.Kind() == kindUndef {
		return "", nil
	}
	if !options.IsObject() {
		return "", iso.typeError("The second argument to import() must be an object")
	}
	with, err := ignition.GetV(ctx, iso, options, "with")
	if err != nil || with.Kind() == kindUndef {
		return "", err
	}
	if !with.IsObject() {
		return "", iso.typeError("The 'with' option must be an object")
	}
	keys, err := ignition.OwnKeys(ctx, iso, with)
	if err != nil {
		return "", err
	}
	var l []ast.Attribute
	bad := false
	for _, k := range keys {
		if value.IsSymbolKey(k) {
			continue
		}
		d, err := ignition.GetOwn(ctx, iso, with, k)
		if err != nil {
			return "", err
		}
		if d == nil || !d.Enumerable {
			continue
		}
		v, err := ignition.GetV(ctx, iso, with, k)
		if err != nil {
			return "", err
		}
		if v.Kind() != value.KindString {
			bad = true
			continue
		}
		l = append(l, ast.Attribute{Key: k, Value: v.ToString()})
	}
	if bad {
		return "", iso.typeError("Import attribute value must be a string")
	}
	return ast.AttributeType(l), iso.checkAttributes(l)
}

// ImportMeta implements ignition.Host.
func (iso *Isolate) ImportMeta(src *ignition.Source) V {
	if src.MetaOf != nil {
		src = src.MetaOf
	}
	if o := iso.metas[src]; o != nil {
		return value.FromObject(o)
	}
	o := iso.newObj(nil)
	if iso.metas == nil {
		iso.metas = map[*ignition.Source]*value.Object{}
	}
	iso.metas[src] = o
	if iso.ModuleHost != nil {
		iso.ModuleHost.InitImportMeta(strings.TrimSpace(src.Name), o)
	}
	return value.FromObject(o)
}

// PromiseResult returns the state of the promise p and its result.
func PromiseResult(p V) (value.PromiseState, V) {
	d := p.Obj().PromiseData()
	return d.State, d.Result
}

// OnRejected calls f if the promise p is rejected.
func (iso *Isolate) OnRejected(p V, f func(V)) {
	iso.react(p.Obj().PromiseData(), func(_ Ctx, s value.PromiseState, v V) {
		if s == value.PromiseRejected {
			f(v)
		}
	})
}

// NewFunction returns a function implemented by f.
func (iso *Isolate) NewFunction(name string, length int, f value.NativeFunc) V {
	return iso.fn(name, length, f)
}
