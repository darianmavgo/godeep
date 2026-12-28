package ast

// Attribute is one import attribute.
type Attribute struct{ Key, Value string }

// AttributeType returns the value of the attribute type, or "".
func AttributeType(l []Attribute) string {
	for _, a := range l {
		if a.Key == "type" {
			return a.Value
		}
	}
	return ""
}

// ModuleRequest is one `from "specifier"` of a module.
type ModuleRequest struct {
	Specifier string
	Type      string // the type attribute: "json", "text", ...
	Defer     bool   // import defer
	Pos       int
	// Attributes is all of them, for the host to check.
	Attributes []Attribute
}

// ImportEntry binds Local to the export Name of a request; Name is "" for the
// namespace.
type ImportEntry struct {
	Request int
	Name    string
	Local   *Ident
	Pos     int // of the name
	start   int // where the entry is if Local is declared twice
}

// ExportEntry exports, under Name, a local variable, or something of another
// module when Request >= 0: its export Import, or its namespace if that is "".
// Name is "" for export *.
type ExportEntry struct {
	Name    string
	Local   string
	Request int
	Import  string
	Pos     int
}

// Module is what a Program parsed with ParseModule has besides statements.
type Module struct {
	Requests []ModuleRequest
	Imports  []ImportEntry
	Exports  []ExportEntry
	Async    bool // has top-level await
}

// ParseModule parses the source text of a module.
func ParseModule(src string) (*Program, error) {
	return ParseModuleWith(src, Options{})
}

// ParseModuleWith is ParseModule with the options of the surrounding code.
func ParseModuleWith(src string, opt Options) (*Program, error) {
	return parse(src, Options{Strict: true, ExperimentalRegexp: opt.ExperimentalRegexp, NestLimit: opt.NestLimit, Blocks: opt.Blocks}, &Module{})
}

const defaultName = "*default*"

func (p *parser) moduleItem() Stmt {
	switch p.cur.Kind {
	case TokImport:
		if n := p.peek(); n.Kind != TokLParen && n.Kind != TokDot {
			p.importDecl()
			return nil
		}
	case TokExport:
		return p.exportDecl()
	}
	return p.stmt(true)
}

// exportName is the name after as in an import or export list.
func (p *parser) exportName() Token {
	t := p.cur
	if t.Kind == TokString {
		for i, r := range t.Lit {
			if r == 0xFFFD && t.Lit[i] == 0xED {
				p.fail(t.Pos, "Invalid module export name: contains unpaired surrogate character")
			}
		}
	} else if t.Kind != TokIdent && t.Kind < TokVar {
		p.unexpected(t)
	}
	return p.next()
}

// from parses from "specifier" with {...} and returns the request's index.
func (p *parser) from(deferred bool) int {
	if !p.word("from") {
		p.unexpected(p.cur)
	}
	p.next()
	return p.request(deferred)
}

func (p *parser) request(deferred bool) int {
	if !p.is(TokString) {
		p.unexpected(p.cur)
	}
	t := p.next()
	r := ModuleRequest{Specifier: t.Lit, Defer: deferred, Pos: t.Pos}
	if p.eat(TokWith) {
		p.expect(TokLBrace)

		for !p.is(TokRBrace) {
			k := p.cur
			if k.Kind != TokString && k.Kind != TokIdent && k.Kind < TokVar {
				p.unexpected(k)
			}
			p.next()
			for _, a := range r.Attributes {
				if a.Key == k.Lit {
					p.fail(k.Pos, "Import attribute has duplicate key '%s'", k.Lit)
				}
			}
			p.expect(TokColon)
			if !p.is(TokString) {
				p.unexpected(p.cur)
			}
			r.Attributes = append(r.Attributes, Attribute{k.Lit, p.next().Lit})
			if !p.is(TokRBrace) {
				p.expect(TokComma)
			}
		}
		p.next()
		r.Type = AttributeType(r.Attributes)
	}
	p.semi()
	for i, x := range p.module.Requests {
		if x.Specifier == r.Specifier && x.Type == r.Type && x.Defer == r.Defer && len(x.Attributes) == len(r.Attributes) {
			return i
		}
	}
	p.module.Requests = append(p.module.Requests, r)
	return len(p.module.Requests) - 1
}

func (p *parser) importDecl() {
	start := p.next().Pos
	if p.is(TokString) {
		p.request(false)
		return
	}
	m := p.module
	first := len(m.Imports)
	add := func(name string, pos int, id *Ident) {
		m.Imports = append(m.Imports, ImportEntry{Name: name, Local: id, Pos: pos, start: id.Pos})
	}
	local := func() *Ident {
		if p.cur.Kind >= TokVar {
			p.fail(p.cur.Pos, "Unexpected reserved word")
		}
		return p.bindingIdent()
	}
	deferred := false
	if p.word("defer") && p.peek().Kind == TokStar {
		p.next()
		deferred = true
	}
	list := deferred || !p.is(TokIdent)
	if !list {
		pos := p.cur.Pos
		add("default", pos, p.bindingIdent())
		list = p.eat(TokComma)
	}
	switch {
	case !list:
	case p.eat(TokStar):
		if !p.word("as") {
			p.unexpected(p.cur)
		}
		p.next()
		add("", start, p.bindingIdent())
		m.Imports[len(m.Imports)-1].start = start
	default:
		p.expect(TokLBrace)
		for !p.is(TokRBrace) {
			t := p.exportName()
			if p.word("as") {
				p.next()
				add(t.Lit, t.Pos, local())
			} else {
				if t.Kind == TokString {
					p.unexpected(p.cur)
				}
				if t.Kind >= TokVar {
					p.fail(t.Pos, "Unexpected reserved word")
				}
				n := p.identName(t)
				if n == "eval" || n == "arguments" {
					p.fail(t.Pos, "Unexpected eval or arguments in strict mode")
				}
				add(n, t.Pos, &Ident{Name: n, Pos: t.Pos})
			}
			if !p.is(TokRBrace) {
				p.expect(TokComma)
			}
		}
		p.next()
	}
	req := p.from(deferred)
	for i := first; i < len(m.Imports); i++ {
		m.Imports[i].Request = req
	}
}

func (p *parser) addExport(e ExportEntry) {
	p.module.Exports = append(p.module.Exports, e)
}

// checkDuplicates reports the last name that is exported twice.
func (p *parser) checkDuplicates() {
	seen := map[string]bool{}
	var last *ExportEntry
	for i := range p.module.Exports {
		if e := &p.module.Exports[i]; e.Name != "" {
			if seen[e.Name] {
				last = e
			}
			seen[e.Name] = true
		}
	}
	if last != nil {
		p.fail(last.Pos, "Duplicate export of '%s'", last.Name)
	}
}

func (p *parser) exportDecl() Stmt {
	p.next()
	pos := p.cur.Pos
	local := func(id *Ident) { p.addExport(ExportEntry{Name: id.Name, Local: id.Name, Request: -1, Pos: pos}) }
	switch t := p.cur; {
	case t.Kind == TokDefault:
		if t.Escaped {
			p.unexpected(t)
		}
		p.next()
		return p.exportDefault(pos)
	case t.Kind == TokStar:
		p.next()
		e := ExportEntry{Pos: t.Pos}
		if p.word("as") {
			p.next()
			e.Pos = p.cur.Pos
			e.Name = p.exportName().Lit
		}
		e.Request = p.from(false)
		p.addExport(e)
		return nil
	case t.Kind == TokLBrace:
		p.exportList()
		return nil
	case t.Kind == TokVar, t.Kind == TokConst, p.letDecl():
		s := p.stmt(true)
		for _, d := range s.(*VarDeclList).Decls {
			boundNames(d.Target, local)
		}
		return s
	case t.Kind == TokFunction, t.Kind == TokClass, p.word("async"):
		if t.Kind == TokIdent {
			if n := p.peek(); n.Kind != TokFunction || n.NewlineBefore {
				p.unexpected(t)
			}
		}
		s := p.stmt(true)
		switch s := s.(type) {
		case *FuncDecl:
			local(s.Id)
		case *ClassDecl:
			local(s.Id)
		}
		return s
	default:
		p.unexpected(t)
	}
	return nil
}

func (p *parser) exportList() {
	p.next()
	var l []ExportEntry
	var bad *Token // a name that only a re-export may have
	for !p.is(TokRBrace) {
		t := p.exportName()
		if t.Kind != TokIdent || strictReserved[t.Lit] || t.Lit == "await" {
			if bad == nil {
				bad = &t
			}
		}
		e := ExportEntry{Name: t.Lit, Local: t.Lit, Request: -1, Pos: t.Pos}
		if p.word("as") {
			p.next()
			e.Name = p.exportName().Lit
		}
		l = append(l, e)
		if !p.is(TokRBrace) {
			p.expect(TokComma)
		}
	}
	p.next()
	if p.word("from") {
		req := p.from(false)
		for i := range l {
			l[i].Request, l[i].Import, l[i].Local = req, l[i].Local, ""
		}
	} else {
		if bad != nil {
			p.unexpected(*bad)
		}
		p.semi()
	}
	for _, e := range l {
		p.addExport(e)
	}
}

func (p *parser) exportDefault(pos int) Stmt {
	add := func(local string) {
		p.addExport(ExportEntry{Name: "default", Local: local, Request: -1, Pos: pos})
	}
	t := p.cur
	async := false
	if p.word("async") {
		n := p.peek()
		async = n.Kind == TokFunction && !n.NewlineBefore
	}
	if t.Kind == TokFunction || async {
		// A declaration, which is hoisted even without a name.
		f := p.funcExpr().(*FuncExpr).Fn
		id := &Ident{Name: f.Name, Pos: t.Pos}
		if f.Name == "" {
			f.Name, id.Name = "default", defaultName
		}
		f.SelfName = nil
		add(id.Name)
		return &FuncDecl{Name: id.Name, Fn: f, Id: id}
	}
	var e Expr
	if t.Kind == TokClass {
		c := p.class(false)
		if c.Name != "" {
			add(c.Name)
			return &ClassDecl{Id: &Ident{Name: c.Name, Pos: t.Pos}, Class: c}
		}
		e = c
	} else {
		e = p.assign()
		p.checkCover()
		p.semi()
	}
	add(defaultName)
	return &VarDeclList{Kind: TokConst, Decls: []*VarDecl{{Target: &Ident{Name: defaultName, Pos: t.Pos}, Init: e}}}
}

// declareImports adds the bindings that imports make.
func (r *resolver) declareImports(m *Module) {
	for _, e := range m.Imports {
		r.declLex(e.Local, VarConst).Import = e.Name != ""
	}
}

// checkExports captures the variables of a module, which live in Envs that
// exist before it runs, and checks that what it exports is among them.
func (r *resolver) checkExports(m *Module) {
	for _, s := range []*Scope{r.prog.Fn.Scope, r.prog.Scope} {
		for _, v := range s.Vars {
			v.Captured = true
			v.Hole = v.Lexical()
		}
	}
	for _, e := range m.Exports {
		if e.Request >= 0 {
			continue
		}
		v := r.prog.Scope.Lookup(e.Local)
		if v == nil {
			v = r.prog.Fn.Scope.Lookup(e.Local)
		}
		if v == nil {
			r.p.fail(e.Pos, "Export '%s' is not defined in module", e.Local)
		}
		v.Exported, v.Shared = true, true
	}
}
