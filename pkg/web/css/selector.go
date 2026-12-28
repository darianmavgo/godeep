package css

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Compound is one simple-selector sequence.
type Compound struct {
	Tag     string
	ID      string
	Classes []string
	Attrs   []AttrSel
	Pseudos []Pseudo
	NoNS    bool // |tag: only an element in no namespace
}

// AttrSel is [name], or [name op value] with op one of = ~= |= ^= $= *=.
type AttrSel struct {
	Name, Op, Value string
	FoldCase        bool
}

// Pseudo is a pseudo-class. A and B hold an+b for the nth family; Args holds
// the list inside :not(), :is(), and :where().
type Pseudo struct {
	Name  string
	A, B  int
	Args  []Selector
	Words []string // of :dir() and :lang(), in small letters
	Attr  *AttrSel // of anyNS, for [*|name]
}

// Selector is a compound list. Combs[i] joins Parts[i] and Parts[i+1]
// and is ' ' (descendant), '>' (child), '+' (next sibling), or '~'.
// PseudoElem is "before", "after", "placeholder" or "marker" for rules on those
// pseudo-elements.
type Selector struct {
	Parts      []Compound
	Combs      []byte
	PseudoElem string
}

// Spec is the (id, class, type) specificity.
func (s Selector) Spec() [3]int {
	var spec [3]int
	for _, c := range s.Parts {
		if c.ID != "" {
			spec[0]++
		}
		spec[1] += len(c.Classes) + len(c.Attrs)
		if c.Tag != "" && c.Tag != "*" {
			spec[2]++
		}
		for _, p := range c.Pseudos {
			switch p.Name {
			case "where":
			case "not", "is", "has", "nth-child", "nth-last-child":
				if p.Name[0] == 'n' && p.Name != "not" {
					spec[1]++
				}
				var most [3]int
				for _, a := range p.Args {
					if p.Name == "has" { // without the element itself, which starts it
						a.Parts = a.Parts[1:]
					}
					if sp := a.Spec(); lessSpec(most, sp) {
						most = sp
					}
				}
				for i := range spec {
					spec[i] += most[i]
				}
			case "host", "host-context", "slotted", "part":
				if p.Name == "slotted" || p.Name == "part" {
					spec[2]++
				} else {
					spec[1]++
				}
				if p.Name != "part" && len(p.Args) > 0 {
					for i, v := range p.Args[0].Spec() {
						spec[i] += v
					}
				}
			default:
				spec[1]++
			}
		}
	}
	if s.PseudoElem != "" && s.PseudoElem != litAny {
		spec[1] += strings.Count(s.PseudoElem, ":") // the states of a scroll bar
		spec[2]++
	}
	return spec
}

func lessSpec(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

type selError string

func (e selError) Error() string { return string(e) }

const errSel = selError("selector")

// anyNS is the Pseudo that an attribute with any prefix is kept as: the
// indexes by attribute know only whole names.
const anyNS = "*|"

// ParseSelectors parses a comma list as querySelector does: one bad selector
// makes the whole list an error.
func ParseSelectors(s string) ([]Selector, error) {
	if strings.ContainsAny(s, "\r\f\x00") { // as the text of a style sheet is read
		s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\f", "\n", "\x00", "\ufffd").Replace(s)
	}
	p := &selParser{s: s, open: true}
	list, err := p.list(false)
	if err != nil {
		return nil, err
	}
	if p.i < len(p.s) {
		return nil, errSel
	}
	return list, nil
}

// parseSelectorList is the stylesheet version. It keeps the selectors it
// understands, so one unsupported selector does not drop its neighbors.
func parseSelectorList(s string) []Selector {
	var out []Selector
	for _, part := range splitTop(s, ',') {
		if sel, err := parseSelector(part); err == nil {
			out = append(out, sel)
		}
	}
	return out
}

func parseSelector(s string) (Selector, error) {
	list, err := ParseSelectors(s)
	if err != nil || len(list) != 1 {
		return Selector{}, errSel
	}
	return list[0], nil
}

// splitTop splits on sep outside of quotes, brackets, and parentheses.
func splitTop(s string, sep byte) []string {
	var out []string
	start, depth, quote := 0, 0, byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
		case c == sep && depth <= 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

type selParser struct {
	open  bool // the end of the text closes what is open, as for a script's selector
	s     string
	i     int
	depth int
	inHas bool // in the argument of a :has(), which can't hold another one
}

func (p *selParser) peek() byte {
	if p.i < len(p.s) {
		return p.s[p.i]
	}
	return 0
}

func (p *selParser) space() bool {
	start := p.i
	for p.i < len(p.s) && isSpace(p.s[p.i]) {
		p.i++
	}
	return p.i > start
}

// list parses up to the end of input, or up to ')' when nested.
func (p *selParser) list(nested bool) ([]Selector, error) {
	var out []Selector
	for {
		sel, err := p.complex(nested)
		if err != nil {
			return nil, err
		}
		out = append(out, sel)
		if p.peek() != ',' {
			return out, nil
		}
		p.i++
	}
}

// forgivingList is the argument of :is() and :where(). A selector in it that
// Gomium doesn't know matches nothing, and the others still count.
func (p *selParser) forgivingList() []Selector {
	var out []Selector
	for {
		start, depth, inHas := p.i, p.depth, p.inHas
		if sel, err := p.complex(true); err == nil && (p.i >= len(p.s) || p.peek() == ',' || p.peek() == ')') {
			out = append(out, sel)
		} else {
			p.i, p.depth, p.inHas = start, depth, inHas
			p.skipSelector()
		}
		if p.peek() != ',' {
			return out
		}
		p.i++
	}
}

// skipSelector goes to the comma or the bracket that ends this argument.
func (p *selParser) skipSelector() {
	for open := 0; p.i < len(p.s); p.i++ {
		switch p.s[p.i] {
		case '\\':
			p.i++
		case '"', '\'':
			p.i = skipString(p.s, p.i) - 1
		case '(', '[':
			open++
		case ')', ']':
			if open == 0 {
				return
			}
			open--
		case ',':
			if open == 0 {
				return
			}
		}
	}
	p.i = len(p.s)
}

func (p *selParser) relativeList() ([]Selector, error) {
	var out []Selector
	for {
		p.space()
		var lead byte = ' '
		if ch := p.peek(); ch == '>' || ch == '+' || ch == '~' {
			lead = ch
			p.i++
			p.space()
		}
		sel, err := p.complex(true)
		if err != nil {
			return nil, err
		}
		// Prepend :scope + lead combinator so MatchScope(sel, candidate, anchor)
		// evaluates the relative selector anchored at the :has() subject element.
		scopePart := Compound{Pseudos: []Pseudo{{Name: "scope"}}}
		sel.Parts = append([]Compound{scopePart}, sel.Parts...)
		sel.Combs = append([]byte{lead}, sel.Combs...)
		out = append(out, sel)
		if p.peek() != ',' {
			return out, nil
		}
		p.i++
	}
}

func (p *selParser) complex(nested bool) (Selector, error) {
	var sel Selector
	p.space()
	for {
		var c Compound
		var pseudoElem string
		var err error
		if !p.reaching() {
			c, pseudoElem, err = p.compound()
		}
		if err != nil {
			return sel, err
		}
		if pseudoElem != "" {
			if nested {
				return sel, errSel
			}
			sel.PseudoElem = pseudoElem
		}
		sel.Parts = append(sel.Parts, c)
		if pseudoElem == "" && p.reaching() {
			if nested {
				return sel, errSel
			}
			comb, c, pseudoElem, err := p.reach()
			if err != nil {
				return sel, err
			}
			sel.Combs = append(sel.Combs, comb)
			sel.Parts = append(sel.Parts, c)
			sel.PseudoElem = pseudoElem
			if p.space(); p.i < len(p.s) && p.peek() != ',' {
				return sel, errSel
			}
			return sel, nil
		}
		spaced := p.space()
		switch ch := p.peek(); {
		case p.i >= len(p.s), ch == ',', ch == ')' && nested:
			return sel, nil
		case sel.PseudoElem != "":
			return sel, errSel // pseudo-element must be on the rightmost compound
		case ch == '>' || ch == '+' || ch == '~':
			p.i++
			p.space()
			sel.Combs = append(sel.Combs, ch)
		case spaced:
			sel.Combs = append(sel.Combs, ' ')
		default:
			return sel, errSel
		}
	}
}

// reaching reports whether ::slotted() or ::part() comes next.
func (p *selParser) reaching() bool {
	rest := p.s[p.i:]
	if !strings.HasPrefix(rest, "::") {
		return false
	}
	rest = strings.ToLower(rest[2:min(len(rest), 10)])
	return rest == "slotted(" || strings.HasPrefix(rest, "part(")
}

// reach parses ::slotted() or ::part() and what follows it.
func (p *selParser) reach() (comb byte, c Compound, pseudoElem string, err error) {
	p.i += 2
	ps := Pseudo{Name: strings.ToLower(p.ident())}
	p.i++
	if ps.Name == "part" {
		comb = combPart
		var names Compound
		for p.space(); p.peek() != ')' && p.i < len(p.s); p.space() {
			name := p.ident()
			if name == "" {
				return comb, c, "", errSel
			}
			names.Classes = append(names.Classes, name)
		}
		if len(names.Classes) == 0 {
			return comb, c, "", errSel
		}
		ps.Args = []Selector{{Parts: []Compound{names}}}
	} else {
		comb = combSlotted
		if ps.Args, err = p.one(); err != nil {
			return comb, c, "", err
		}
	}
	if !p.close(')') {
		return comb, c, "", errSel
	}
	if p.peek() == ':' {
		if c, pseudoElem, err = p.compound(); err != nil {
			return comb, c, "", err
		}
	}
	c.Pseudos = append([]Pseudo{ps}, c.Pseudos...)
	return comb, c, pseudoElem, nil
}

// one parses the single compound that :host() and the like take.
func (p *selParser) one() ([]Selector, error) {
	p.space()
	args, err := p.list(true)
	if err != nil || len(args) != 1 || len(args[0].Parts) != 1 || p.peek() != ')' && (p.i < len(p.s) || !p.open) {
		return nil, errSel
	}
	return args, nil
}

func (p *selParser) compound() (Compound, string, error) {
	var c Compound
	var pseudoElem string
	start := p.i
	if any, ok := p.prefix(); !ok {
		return c, "", errSel
	} else if c.NoNS = !any; p.i > start && p.peek() != '*' {
		if c.Tag = strings.ToLower(p.ident()); c.Tag == "" {
			return c, "", errSel
		}
	} else if p.peek() == '*' {
		c.Tag = "*"
		p.i++
	} else if name := p.ident(); name != "" {
		c.Tag = strings.ToLower(name)
	}
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case '#':
			p.i++
			id := p.ident()
			if id == "" || c.ID != "" && c.ID != id {
				return c, "", errSel
			}
			c.ID = id
		case '.':
			p.i++
			cl := p.ident()
			if cl == "" {
				return c, "", errSel
			}
			c.Classes = append(c.Classes, cl)
		case '[':
			a, err := p.attr()
			if err != nil {
				return c, "", err
			}
			if name, ok := strings.CutPrefix(a.Name, anyNS); ok {
				a.Name = name
				c.Pseudos = append(c.Pseudos, Pseudo{Name: anyNS, Attr: &a})
				continue
			}
			c.Attrs = append(c.Attrs, a)
		case ':':
			if p.i+1 < len(p.s) && p.s[p.i+1] == ':' {
				if p.reaching() {
					if p.i == start {
						return c, "", errSel
					}
					return c, pseudoElem, nil
				}
				p.i += 2
				name := strings.ToLower(p.ident())
				if name == "-webkit-input-placeholder" {
					name = "placeholder"
				} else if name == "-moz-selection" {
					return c, "", errSel
				} else if part := partName(name); part != "" {
					name = part
				}
				if name == "highlight" && pseudoElem == "" {
					name, ok := p.highlight()
					if !ok {
						return c, "", errSel
					}
					pseudoElem = name
					continue
				}
				if isLit(name) && pseudoElem == "" && p.peek() != '(' {
					if pseudoElem = p.foundMark(name); !p.litEnds() {
						return c, "", errSel
					}
					continue
				}
				if (name == "before" || name == "after" || name == "placeholder" || name == "marker" || name == "backdrop" || name == "selection" || name == "first-line" || name == "first-letter" || partName(name) != "" || barParts[name]) && pseudoElem == "" && p.peek() != '(' {
					pseudoElem = name
					continue
				}
				return c, "", errSel
			}
			if name, _, _ := strings.Cut(pseudoElem, ":"); barParts[name] {
				p.i++
				state := strings.ToLower(p.ident())
				if !barStates[state] {
					return c, "", errSel
				}
				pseudoElem += ":" + state
				continue
			}
			ps, err := p.pseudo()
			if err != nil {
				return c, "", err
			}
			old := ps.Name == "before" || ps.Name == "after" || ps.Name == "first-line" || ps.Name == "first-letter"
			if old && pseudoElem == "" {
				pseudoElem = ps.Name
				continue
			}
			if old {
				return c, "", errSel
			}
			c.Pseudos = append(c.Pseudos, ps)
		default:
			if p.i == start {
				return c, "", errSel
			}
			return c, pseudoElem, nil
		}
	}
	if p.i == start {
		return c, "", errSel
	}
	return c, pseudoElem, nil
}

// prefix goes past a namespace prefix: *| for any, and | for none. Names of
// namespaces aren't known.
func (p *selParser) prefix() (any, ok bool) {
	rest := p.s[p.i:]
	bar := func(at int) bool {
		return at < len(rest) && rest[at] == '|' && !(at+1 < len(rest) && (rest[at+1] == '=' || rest[at+1] == '|'))
	}
	switch {
	case bar(0):
		p.i++
		return false, true
	case rest != "" && rest[0] == '*' && bar(1):
		p.i += 2
		return true, true
	}
	start := p.i
	if name := p.ident(); name != "" && bar(p.i-start) {
		return true, false
	}
	p.i = start
	return true, true
}

// ident reads a CSS identifier, resolving backslash escapes.
func (p *selParser) ident() string {
	var b strings.Builder
	start := p.i
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c == '\\' && p.i+1 == len(p.s) && p.open:
			b.WriteRune(utf8.RuneError)
			p.i++
		case c == '\\' && p.i+1 < len(p.s) && p.s[p.i+1] != '\n':
			p.i++
			b.WriteRune(p.escape())
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80:
			b.WriteByte(c)
			p.i++
		case c >= '0' && c <= '9':
			if p.i == start || p.i == start+1 && p.s[start] == '-' {
				p.i = start
				return ""
			}
			b.WriteByte(c)
			p.i++
		case c == '-':
			b.WriteByte(c)
			p.i++
		default:
			if b.String() == "-" {
				p.i = start
				return ""
			}
			return b.String()
		}
	}
	if b.String() == "-" {
		p.i = start
		return ""
	}
	return b.String()
}

// escape reads what follows a backslash.
func (p *selParser) escape() rune {
	start := p.i
	for p.i < len(p.s) && p.i-start < 6 && unhex(p.s[p.i]) >= 0 {
		p.i++
	}
	if p.i == start {
		r, n := utf8.DecodeRuneInString(p.s[p.i:])
		p.i += n
		return r
	}
	v, _ := strconv.ParseInt(p.s[start:p.i], 16, 32)
	if p.i < len(p.s) && isSpace(p.s[p.i]) {
		p.i++
	}
	if v == 0 || !utf8.ValidRune(rune(v)) {
		return utf8.RuneError
	}
	return rune(v)
}

func (p *selParser) str() (string, error) {
	q := p.s[p.i]
	p.i++
	var b strings.Builder
	for p.i < len(p.s) {
		c := p.s[p.i]
		p.i++
		switch {
		case c == q:
			return b.String(), nil
		case c == '\\' && p.i < len(p.s):
			if p.s[p.i] == '\n' {
				p.i++
				continue
			}
			b.WriteRune(p.escape())
		default:
			b.WriteByte(c)
		}
	}
	if p.open {
		return b.String(), nil
	}
	return "", errSel
}

// close goes past the bracket c.
func (p *selParser) close(c byte) bool {
	if p.i >= len(p.s) {
		return p.open
	}
	if p.s[p.i] != c {
		return false
	}
	p.i++
	return true
}

func (p *selParser) attr() (AttrSel, error) {
	var a AttrSel
	p.i++
	p.space()
	start := p.i
	any, ok := p.prefix()
	prefixed := any && p.i > start
	if a.Name = strings.ToLower(p.ident()); a.Name == "" || !ok {
		return a, errSel
	}
	if prefixed {
		a.Name = anyNS + a.Name
	}
	p.space()
	if c := p.peek(); c != ']' && (c != 0 || !p.open) {
		if c != '=' {
			if c == 0 || !strings.ContainsRune("~|^$*", rune(c)) {
				return a, errSel
			}
			a.Op = string(c)
			p.i++
		}
		if p.peek() != '=' {
			return a, errSel
		}
		a.Op += "="
		p.i++
		p.space()
		if q := p.peek(); q == '"' || q == '\'' {
			v, err := p.str()
			if err != nil {
				return a, err
			}
			a.Value = v
		} else if a.Value = p.ident(); a.Value == "" {
			return a, errSel
		}
		p.space()
		switch flag := p.ident(); strings.ToLower(flag) {
		case "":
		case "i":
			a.FoldCase = true
		case "s":
		default:
			return a, errSel
		}
		p.space()
	}
	if !p.close(']') {
		return a, errSel
	}
	return a, nil
}

func (p *selParser) pseudo() (Pseudo, error) {
	var ps Pseudo
	p.i++
	if ps.Name = strings.ToLower(p.ident()); ps.Name == "" {
		return ps, errSel // includes ::pseudo-elements
	}
	if p.peek() != '(' {
		switch ps.Name {
		case "first-child", "last-child", "only-child", "first-of-type", "last-of-type",
			"only-of-type", "empty", "root", "scope", "link", "any-link", "-webkit-any-link", "visited", "hover",
			"active", "focus", "focus-visible", "focus-within", "target", "target-current", "checked",
			"disabled", "enabled", "placeholder-shown", "autofill", "-webkit-autofill", "required", "optional", "defined", "popover-open", "modal", "open", "fullscreen", "-webkit-full-screen", "picture-in-picture",
			"valid", "invalid", "user-valid", "user-invalid", "in-range", "out-of-range", "read-only", "read-write", "indeterminate", "host", "before", "after", "first-line", "first-letter",
			"playing", "paused", "seeking", "buffering", "stalled", "muted", "volume-locked":
			return ps, nil
		}
		return ps, errSel
	}
	p.i++
	switch ps.Name {
	case "host", "host-context":
		args, err := p.one()
		if err != nil {
			return ps, err
		}
		ps.Args = args
	case "not", "is", "where":
		if p.depth++; p.depth > 32 {
			return ps, errSel
		}
		var args []Selector
		var err error
		if ps.Name == "not" {
			args, err = p.list(true)
		} else {
			args = p.forgivingList()
		}
		p.depth--
		if err != nil || p.peek() != ')' && (p.i < len(p.s) || !p.open) {
			return ps, errSel
		}
		ps.Args = args
	case "has":
		if p.depth++; p.depth > 32 || p.inHas {
			return ps, errSel
		}
		p.inHas = true
		args, err := p.relativeList()
		p.inHas = false
		p.depth--
		if err != nil || p.peek() != ')' && (p.i < len(p.s) || !p.open) {
			return ps, errSel
		}
		ps.Args = args
	case "dir", "lang":
		for {
			p.space()
			var word string
			if c := p.peek(); ps.Name == "lang" && (c == '"' || c == '\'') {
				word, _ = p.str()
			} else {
				word = p.ident()
			}
			if word == "" {
				return ps, errSel
			}
			ps.Words = append(ps.Words, strings.ToLower(word))
			if p.space(); ps.Name == "dir" || p.peek() != ',' {
				break
			}
			p.i++
		}
	case "state":
		p.space()
		word := p.ident()
		if word == "" {
			return ps, errSel
		}
		ps.Words = []string{word}
		p.space()
	case "nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
		end := strings.IndexByte(p.s[p.i:], ')')
		if end < 0 {
			end = len(p.s) - p.i
		}
		if of := ofAt(p.s[p.i : p.i+end]); of >= 0 && strings.HasSuffix(ps.Name, "-child") {
			var ok bool
			if ps.A, ps.B, ok = parseNth(p.s[p.i : p.i+of]); !ok {
				return ps, errSel
			}
			if p.depth++; p.depth > 32 {
				return ps, errSel
			}
			p.i += of + len("of")
			args, err := p.list(true)
			p.depth--
			if err != nil || p.peek() != ')' && (p.i < len(p.s) || !p.open) {
				return ps, errSel
			}
			ps.Args = args
			break
		}
		var ok bool
		if ps.A, ps.B, ok = parseNth(p.s[p.i : p.i+end]); !ok {
			return ps, errSel
		}
		p.i += end
	default:
		return ps, errSel
	}
	if !p.close(')') {
		return ps, errSel
	}
	return ps, nil
}

// ofAt is where the word "of" is in what :nth-child() has, or -1.
func ofAt(s string) int {
	for i := 1; i+2 < len(s); i++ {
		if strings.EqualFold(s[i:i+2], "of") && !isNameByte(s[i+2]) {
			if isSpace(s[i-1]) {
				return i
			}
			return -1
		}
	}
	return -1
}

// parseNth parses the an+b microsyntax.
func parseNth(s string) (a, b int, ok bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "odd":
		return 2, 1, true
	case "even":
		return 2, 0, true
	}
	n := strings.IndexByte(s, 'n')
	if n < 0 {
		v, err := strconv.Atoi(s)
		return 0, v, err == nil
	}
	switch head := s[:n]; head {
	case "", "+":
		a = 1
	case "-":
		a = -1
	default:
		v, err := strconv.Atoi(head)
		if err != nil {
			return 0, 0, false
		}
		a = v
	}
	tail := strings.TrimSpace(s[n+1:])
	if tail == "" {
		return a, 0, true
	}
	if tail[0] != '+' && tail[0] != '-' {
		return 0, 0, false
	}
	num := strings.TrimSpace(tail[1:])
	if num == "" || num[0] == '+' || num[0] == '-' {
		return 0, 0, false
	}
	v, err := strconv.Atoi(num)
	if tail[0] == '-' {
		v = -v
	}
	return a, v, err == nil
}
