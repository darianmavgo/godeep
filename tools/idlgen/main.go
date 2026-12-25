// Command idlgen reads the interface files (.idl) of a Chromium checkout and
// writes what a page's call of a DOM function is checked against:
//
//	go run ./tools/idlgen -src .../third_party/blink/renderer > pkg/web/js/idl.txt
//
// The file has a line for each interface, "Node EventTarget" (its name and
// what it inherits from), and below that one for each function, attribute that
// can be set and constructor. pkg/web/js/idl.go says how they read.
//
//	go run ./tools/idlgen -secure -src .../third_party/blink/renderer > pkg/web/js/secure.txt
//
// writes what is only there in secure contexts: "Navigator bluetooth locks" for
// those members of an interface, "Lock *" for all of one.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

type arg struct {
	typ      string
	optional bool
	variadic bool
}

type op struct {
	name    string
	static  bool
	promise bool
	flagged bool // behind a flag or with a condition
	args    []arg
}

type iface struct {
	name, parent string
	ops          []op // those of the same name are overloads
	sets         []op
	ctors        []op
	includes     []string
	secure       []string // members that only secure contexts have; "*" is all
}

type parser struct {
	toks []string
	at   int
	file string

	partial bool // all members of this part are for secure contexts
}

var (
	ifaces    = map[string]*iface{}
	enums     = map[string][]string{}
	dicts     = map[string]bool{}
	callbacks = map[string]bool{} // functions
	listeners = map[string]bool{} // callback interfaces
	typedefs  = map[string]string{}
	token     = regexp.MustCompile(`"[^"]*"|[-+]?[0-9.][-+0-9.eExXa-fA-F]*|[A-Za-z_][A-Za-z0-9_-]*|\.\.\.|[^\s]`)
	comments  = regexp.MustCompile(`(?s)//[^\n]*|/\*.*?\*/`)
)

func main() {
	src := flag.String("src", "", "third_party/blink/renderer of a Chromium checkout")
	secure := flag.Bool("secure", false, "write what only secure contexts have")
	flag.Parse()
	for _, dir := range []string{"core", "modules", "platform"} {
		err := filepath.WalkDir(filepath.Join(*src, dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "testing" || d.Name() == "tests") {
				return filepath.SkipDir
			}
			if !strings.HasSuffix(p, ".idl") {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			ps := &parser{toks: token.FindAllString(comments.ReplaceAllString(string(b), " "), -1), file: p}
			ps.parse()
			return nil
		})
		if err != nil {
			log.Fatal(err)
		}
	}
	if *secure {
		writeSecure()
		return
	}
	write()
}

func (p *parser) peek() string {
	if p.at < len(p.toks) {
		return p.toks[p.at]
	}
	return ""
}

func (p *parser) next() string {
	t := p.peek()
	p.at++
	return t
}

func (p *parser) eat(t string) bool {
	if p.peek() == t {
		p.at++
		return true
	}
	return false
}

func (p *parser) want(t string) {
	if got := p.next(); got != t {
		log.Fatalf("%s: %q where %q should be, after %v", p.file, got, t, p.toks[max(0, p.at-8):min(p.at, len(p.toks))])
	}
}

// attrs reads [A, B=c, D(e)] and returns the names, with what is behind =.
func (p *parser) attrs() map[string]string {
	m := map[string]string{}
	if !p.eat("[") {
		return m
	}
	depth, name := 0, ""
	for {
		switch t := p.next(); {
		case t == "":
			log.Fatalf("%s: [ without ]", p.file)
		case t == "]" && depth == 0:
			return m
		case t == "(" || t == "[":
			depth++
		case t == ")" || t == "]":
			depth--
		case t == "," && depth == 0:
			name = ""
		case name == "":
			name = t
			m[name] = ""
		case t != "=":
			m[name] += t
		}
	}
}

func (p *parser) skipTo(end string) {
	depth := 0
	for p.at < len(p.toks) {
		switch t := p.next(); {
		case t == end && depth == 0:
			return
		case t == "{" || t == "(" || t == "[":
			depth++
		case t == "}" || t == ")" || t == "]":
			depth--
		}
	}
}

func get(name string) *iface {
	f := ifaces[name]
	if f == nil {
		f = &iface{name: name}
		ifaces[name] = f
	}
	return f
}

func (p *parser) parse() {
	for p.at < len(p.toks) {
		at := p.attrs()
		switch t := p.next(); t {
		case "enum":
			n := p.next()
			p.want("{")
			for !p.eat("}") {
				enums[n] = append(enums[n], strings.Trim(p.next(), `"`))
				p.eat(",")
			}
			p.eat(";")
		case "typedef":
			p.attrs()
			ty := p.typ()
			typedefs[p.next()] = ty
			p.want(";")
		case "dictionary":
			dicts[p.next()] = true
			p.skipTo("{")
			p.skipTo("}")
			p.eat(";")
		case "callback":
			if p.eat("interface") {
				listeners[p.next()] = true
				p.skipTo("{")
				p.skipTo("}")
				p.eat(";")
				break
			}
			p.eat("constructor")
			callbacks[p.next()] = true
			p.skipTo(";")
		case "partial":
			switch k := p.next(); k {
			case "interface":
				p.eat("mixin")
				f := get(p.next())
				_, secure := at["SecureContext"]
				all := secure && !slices.Contains(f.secure, "*")
				p.partial = all
				p.body(f, at)
				p.partial = false
			case "namespace":
				p.namespace(at)
			default: // a dictionary
				p.skipTo("{")
				p.skipTo("}")
				p.eat(";")
			}
		case "interface":
			mixin := p.eat("mixin")
			f := get(p.next())
			_, secure := at["SecureContext"]
			if secure && !mixin {
				f.secure = append(f.secure, "*")
			}
			p.partial = secure && mixin
			p.body(f, at)
			p.partial = false
		case "namespace":
			p.namespace(at)
		default: // A includes B;
			if p.eat("includes") {
				f := get(t)
				f.includes = append(f.includes, p.next())
				p.want(";")
				break
			}
			log.Fatalf("%s: %q", p.file, t)
		}
	}
}

// namespace reads one as an interface whose functions are all static.
func (p *parser) namespace(at map[string]string) {
	f := get(p.next())
	if _, ok := at["SecureContext"]; ok {
		f.secure = append(f.secure, "*")
	}
	p.body(f, at)
	for i := range f.ops {
		f.ops[i].static = true
	}
}

func conditional(at map[string]string) bool {
	_, a := at["RuntimeEnabled"]
	_, b := at["ContextEnabled"]
	return a || b
}

func (p *parser) body(f *iface, at map[string]string) {
	if p.eat(":") {
		f.parent = p.next()
	}
	all := conditional(at)
	p.want("{")
	for !p.eat("}") {
		at := p.attrs()
		flagged := all || conditional(at)
		_, secure := at["SecureContext"]
		only := func(name string) {
			if secure || p.partial {
				f.secure = append(f.secure, name)
			}
		}
		switch p.peek() {
		case "constructor":
			p.next()
			f.ctors = append(f.ctors, op{args: p.args(), flagged: flagged})
			p.want(";")
			continue
		case "const", "iterable", "async_iterable", "async", "maplike", "setlike", "stringifier":
			p.skipTo(";")
			continue
		case "getter", "setter", "deleter":
			p.next()
			p.typ()
			if p.peek() == "(" { // without a name
				p.skipTo(";")
				continue
			}
			n := p.next()
			f.ops = append(f.ops, op{name: n, args: p.args(), flagged: flagged})
			p.want(";")
			continue
		}
		static := p.eat("static")
		readonly := p.eat("readonly")
		if p.eat("maplike") || p.eat("setlike") {
			p.skipTo(";")
			continue
		}
		p.eat("inherit")
		if p.peek() == "attribute" {
			p.next()
			p.attrs()
			ty := p.typ()
			n := p.next()
			only(n)
			if !readonly {
				f.sets = append(f.sets, op{name: n, static: static, flagged: flagged, args: []arg{{typ: ty}}})
			}
			p.want(";")
			continue
		}
		ty := p.typ()
		n := p.next()
		only(n)
		f.ops = append(f.ops, op{name: n, static: static, promise: strings.HasPrefix(ty, "Promise"), args: p.args(), flagged: flagged})
		p.want(";")
	}
	p.eat(";")
}

func (p *parser) args() (l []arg) {
	p.want("(")
	for !p.eat(")") {
		at := p.attrs()
		a := arg{optional: p.eat("optional")}
		for k, v := range p.attrs() {
			at[k] = v
		}
		a.typ = p.typ()
		a.variadic = p.eat("...")
		p.next()
		if p.eat("=") {
			for p.peek() != "," && p.peek() != ")" {
				if t := p.next(); t == "{" || t == "[" {
					p.next()
				}
			}
		}
		p.eat(",")
		if !conditional(at) {
			l = append(l, a)
		}
	}
	return l
}

// typ reads a type. Of a union only the word is kept.
func (p *parser) typ() string {
	at := p.attrs()
	t := ""
	if p.eat("(") {
		var parts []string
		for {
			parts = append(parts, p.typ())
			if p.eat(")") {
				break
			}
			p.want("or")
		}
		t = "(" + strings.Join(parts, "|") + ")"
	} else {
		t = p.next()
		for t == "unsigned" || t == "unrestricted" || (t == "long" || t == "unsigned long") && p.peek() == "long" {
			t += " " + p.next()
		}
		if p.eat("<") {
			var in []string
			for {
				in = append(in, p.typ())
				if p.eat(">") {
					break
				}
				p.want(",")
			}
			t += "<" + strings.Join(in, ",") + ">"
		}
	}
	if _, ok := at["LegacyNullToEmptyString"]; ok {
		t += "" // null is an empty string, which needs no check
	}
	if p.eat("?") {
		t += "?"
	}
	return t
}

// code is how the table writes a type.
func code(t string) string {
	t, null := strings.CutSuffix(t, "?")
	c := ""
	switch d, ok := typedefs[t]; {
	case ok:
		c = code(d)
	case t == "double":
		c = "D"
	case t == "float":
		c = "R"
	case t == "unrestricted double" || t == "unrestricted float" || t == "octet" || t == "byte" || strings.HasSuffix(t, "short") || strings.HasSuffix(t, "long"):
		c = "N"
	case strings.HasPrefix(t, "("):
		// Of a union only one that is a string for everything but objects is checked.
		for _, m := range strings.Split(strings.Trim(t, "()"), "|") {
			switch m = strings.TrimSuffix(m, "?"); {
			case m == "DOMString" || m == "USVString":
				c = "T"
			case ifaces[m] == nil && typedefs[m] == "":
				return "-"
			}
		}
		if c == "" {
			return "-"
		}
	case t == "DOMString" || t == "USVString" || t == "ByteString":
		c = "T"
	case strings.HasPrefix(t, "sequence<") || strings.HasPrefix(t, "FrozenArray<"):
		c = "Q"
	case enums[t] != nil:
		c = "E" + t
	case dicts[t]:
		c = "O" + t
	case callbacks[t]:
		c = "F"
	case listeners[t]:
		c = "L"
	case ifaces[t] != nil:
		c = "I" + t
	default:
		return "-"
	}
	if null && !strings.HasSuffix(c, "?") {
		c += "?"
	}
	return c
}

// line writes the overloads l as one entry. Types are only kept where all
// overloads agree.
func line(kind string, l []op) string {
	if len(l) > 1 && slices.ContainsFunc(l, func(o op) bool { return !o.flagged }) {
		l = slices.DeleteFunc(slices.Clone(l), func(o op) bool { return o.flagged })
	}
	need := 1 << 20
	var types []string
	for i, o := range l {
		n := 0
		var ts []string
		for _, a := range o.args {
			if !a.optional && !a.variadic {
				n++
			}
			c := code(a.typ)
			if a.variadic {
				c = "*" + c
			}
			ts = append(ts, c)
		}
		need = min(need, n)
		if i == 0 {
			types = ts
			continue
		}
		for j := range types {
			if j >= len(ts) || ts[j] != types[j] {
				types[j] = "-"
			}
		}
	}
	if len(l) > 1 {
		for j := range types {
			if len(l) > 1 && strings.HasPrefix(types[j], "*") {
				types[j] = "-"
			}
		}
	}
	for len(types) > 0 && types[len(types)-1] == "-" {
		types = types[:len(types)-1]
	}
	flags := kind
	if l[0].static {
		flags += "s"
	}
	if l[0].promise {
		flags += "p"
	}
	return strings.TrimRight(fmt.Sprintf(" %s%d %s %s", flags, need, l[0].name, strings.Join(types, " ")), " ")
}

func write() {
	w := bufio.NewWriter(os.Stdout)
	defer w.Flush()
	fmt.Fprintln(w, "# Made by tools/idlgen from Chromium 162.0.8227.0's interface files. Don't edit.")
	mixin := map[string]bool{}
	for _, f := range ifaces {
		for _, m := range f.includes {
			mixin[m] = true
		}
	}
	names := make([]string, 0, len(ifaces))
	for n := range ifaces {
		if !mixin[n] {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	used := map[string]bool{}
	for _, n := range names {
		f := ifaces[n]
		ops, sets := slices.Clone(f.ops), slices.Clone(f.sets)
		for _, m := range f.includes {
			if x := ifaces[m]; x != nil {
				ops, sets = append(ops, x.ops...), append(sets, x.sets...)
			}
		}
		var lines []string
		group := func(kind string, l []op) {
			by := map[string][]op{}
			var order []string
			for _, o := range l {
				k := fmt.Sprint(o.name, o.static)
				if by[k] == nil {
					order = append(order, k)
				}
				by[k] = append(by[k], o)
			}
			for _, k := range order {
				s := line(kind, by[k])
				if kind == "=" && strings.HasSuffix(s, " "+by[k][0].name) {
					continue // nothing to check
				}
				lines = append(lines, s)
			}
		}
		if len(f.ctors) > 0 {
			for i := range f.ctors {
				f.ctors[i].name = "constructor"
			}
			group("c", f.ctors)
		}
		group(".", ops)
		group("=", sets)
		fmt.Fprintln(w, strings.TrimSpace(n+" "+f.parent))
		for _, l := range lines {
			fmt.Fprintln(w, l)
			for _, t := range strings.Fields(l)[2:] {
				if t = strings.Trim(t, "*?"); t[0] == 'E' {
					used[t[1:]] = true
				}
			}
		}
	}
	var es []string
	for e := range used {
		es = append(es, e)
	}
	sort.Strings(es)
	for _, e := range es {
		fmt.Fprintf(w, "enum %s %s\n", e, strings.Join(enums[e], "|"))
	}
}

func writeSecure() {
	w := bufio.NewWriter(os.Stdout)
	defer w.Flush()
	fmt.Fprintln(w, "# Made by tools/idlgen -secure from Chromium 162.0.8227.0's interface files. Don't edit.")
	mixin := map[string]bool{}
	for _, f := range ifaces {
		for _, m := range f.includes {
			mixin[m] = true
		}
	}
	for _, n := range slices.Sorted(maps.Keys(ifaces)) {
		f := ifaces[n]
		if mixin[n] {
			continue
		}
		l := slices.Clone(f.secure)
		for _, m := range f.includes {
			if x := ifaces[m]; x != nil {
				l = append(l, x.secure...)
			}
		}
		slices.Sort(l)
		if l = slices.Compact(l); slices.Contains(l, "*") {
			l = []string{"*"}
		}
		if len(l) > 0 {
			fmt.Fprintln(w, n, strings.Join(l, " "))
		}
	}
}
