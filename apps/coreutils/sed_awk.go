package coreutils

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func init() {
	prog.Register(prog.Program{Name: "sed", Usage: "sed [-n] [-e SCRIPT]... [SCRIPT] [FILE...]: stream editor", Main: sedProg})
	prog.Register(prog.Program{Name: "awk", Usage: "awk [-F SEP] PROGRAM [FILE...]: pattern scanning and processing", Main: awkProg})
}

// --- sed ---

type sedAddr struct {
	kind   byte // 0=any, 'n'=line number, 'r'=regex
	line   int
	end    int // >0 for N,M range
	re     *regexp.Regexp
}

func (a sedAddr) match(lineNo int, text string) bool {
	switch a.kind {
	case 0:
		return true
	case 'n':
		if a.end > 0 {
			return lineNo >= a.line && lineNo <= a.end
		}
		return lineNo == a.line
	case 'r':
		return a.re.MatchString(text)
	default:
		return false
	}
}

type sedCmd struct {
	addr    sedAddr
	op      byte // 's', 'd', 'p'
	re      *regexp.Regexp
	repl    string
	global  bool
	printOn bool
}

func parseSedCommands(scripts []string) ([]sedCmd, error) {
	var cmds []sedCmd
	for _, script := range scripts {
		for _, raw := range splitSedStatements(script) {
			s := strings.TrimSpace(raw)
			if s == "" || strings.HasPrefix(s, "#") {
				continue
			}
			cmd, err := parseOneSedCmd(s)
			if err != nil {
				return nil, err
			}
			cmds = append(cmds, cmd)
		}
	}
	if len(cmds) == 0 {
		return nil, errors.New("sed: empty script")
	}
	return cmds, nil
}

func splitSedStatements(script string) []string {
	var out []string
	var cur strings.Builder
	var delim byte
	inSubst := 0 // 0=none, 1=pattern, 2=replacement
	inRegexAddr := false
	escaped := false

	for i := 0; i < len(script); i++ {
		c := script[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			continue
		}
		if c == '\\' {
			cur.WriteByte(c)
			escaped = true
			continue
		}
		if inSubst > 0 {
			cur.WriteByte(c)
			if c == delim {
				inSubst++
				if inSubst > 2 {
					inSubst = 0
				}
			}
			continue
		}
		if inRegexAddr {
			cur.WriteByte(c)
			if c == '/' {
				inRegexAddr = false
			}
			continue
		}
		if c == ';' || c == '\n' {
			out = append(out, cur.String())
			cur.Reset()
			continue
		}
		if c == '/' && strings.TrimSpace(cur.String()) == "" {
			inRegexAddr = true
			cur.WriteByte(c)
			continue
		}
		if c == 's' && i+1 < len(script) {
			trimmed := strings.TrimSpace(cur.String())
			// Start of s/old/new/ after optional address
			if trimmed == "" || trimmed[len(trimmed)-1] == '/' || (trimmed[len(trimmed)-1] >= '0' && trimmed[len(trimmed)-1] <= '9') {
				delim = script[i+1]
				inSubst = 1
				cur.WriteByte(c)
				cur.WriteByte(delim)
				i++
				continue
			}
		}
		cur.WriteByte(c)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func parseOneSedCmd(s string) (sedCmd, error) {
	var addr sedAddr
	rest := s

	if strings.HasPrefix(rest, "/") {
		end := -1
		for i := 1; i < len(rest); i++ {
			if rest[i] == '\\' {
				i++
				continue
			}
			if rest[i] == '/' {
				end = i
				break
			}
		}
		if end < 0 {
			return sedCmd{}, fmt.Errorf("sed: unterminated address regex in %q", s)
		}
		re, err := regexp.Compile(rest[1:end])
		if err != nil {
			return sedCmd{}, fmt.Errorf("sed: bad address regex: %w", err)
		}
		addr = sedAddr{kind: 'r', re: re}
		rest = strings.TrimSpace(rest[end+1:])
	} else if len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9' {
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		n, _ := strconv.Atoi(rest[:i])
		addr = sedAddr{kind: 'n', line: n}
		rest = rest[i:]
		if strings.HasPrefix(rest, ",") {
			rest = rest[1:]
			j := 0
			for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
				j++
			}
			if j == 0 {
				return sedCmd{}, fmt.Errorf("sed: bad address range in %q", s)
			}
			m, _ := strconv.Atoi(rest[:j])
			addr.end = m
			rest = rest[j:]
		}
		rest = strings.TrimSpace(rest)
	}

	if rest == "" {
		return sedCmd{}, fmt.Errorf("sed: missing command in %q", s)
	}

	switch rest[0] {
	case 'd':
		return sedCmd{addr: addr, op: 'd'}, nil
	case 'p':
		return sedCmd{addr: addr, op: 'p'}, nil
	case 's':
		if len(rest) < 4 {
			return sedCmd{}, fmt.Errorf("sed: malformed s command %q", rest)
		}
		delim := rest[1]
		parts := make([]string, 0, 3)
		var cur strings.Builder
		escaped := false
		idx := 2
		for idx < len(rest) && len(parts) < 2 {
			c := rest[idx]
			idx++
			if escaped {
				if c != delim {
					cur.WriteByte('\\')
				}
				cur.WriteByte(c)
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == delim {
				parts = append(parts, cur.String())
				cur.Reset()
				continue
			}
			cur.WriteByte(c)
		}
		if len(parts) < 2 {
			return sedCmd{}, fmt.Errorf("sed: unterminated s command %q", rest)
		}
		flags := rest[idx:]
		pat := parts[0]
		repl := parts[1]
		var global, fold, printOn bool
		for k := 0; k < len(flags); k++ {
			switch flags[k] {
			case 'g':
				global = true
			case 'i', 'I':
				fold = true
			case 'p':
				printOn = true
			case ' ':
			default:
				return sedCmd{}, fmt.Errorf("sed: unknown s flag %q", flags[k])
			}
		}
		if fold {
			pat = "(?i)" + pat
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return sedCmd{}, fmt.Errorf("sed: bad regex %q: %w", pat, err)
		}
		return sedCmd{addr: addr, op: 's', re: re, repl: repl, global: global, printOn: printOn}, nil
	default:
		return sedCmd{}, fmt.Errorf("sed: unsupported command %q", rest)
	}
}

func sedExpandRepl(repl string, match string, groups []string) string {
	var out strings.Builder
	for i := 0; i < len(repl); i++ {
		if repl[i] == '\\' && i+1 < len(repl) {
			next := repl[i+1]
			if next >= '1' && next <= '9' {
				idx := int(next - '0')
				if idx < len(groups) {
					out.WriteString(groups[idx])
				}
				i++
				continue
			}
			switch next {
			case 'n':
				out.WriteByte('\n')
			case 't':
				out.WriteByte('\t')
			case '&', '\\':
				out.WriteByte(next)
			default:
				out.WriteByte(next)
			}
			i++
			continue
		}
		if repl[i] == '&' {
			out.WriteString(match)
			continue
		}
		out.WriteByte(repl[i])
	}
	return out.String()
}

func sedSubstitute(line string, cmd sedCmd) (string, bool) {
	if !cmd.re.MatchString(line) {
		return line, false
	}
	if cmd.global {
		var out strings.Builder
		last := 0
		for _, loc := range cmd.re.FindAllStringSubmatchIndex(line, -1) {
			out.WriteString(line[last:loc[0]])
			groups := make([]string, len(loc)/2)
			for g := 0; g < len(loc)/2; g++ {
				if loc[2*g] >= 0 && loc[2*g+1] >= 0 {
					groups[g] = line[loc[2*g]:loc[2*g+1]]
				}
			}
			out.WriteString(sedExpandRepl(cmd.repl, groups[0], groups))
			last = loc[1]
		}
		out.WriteString(line[last:])
		return out.String(), true
	}
	loc := cmd.re.FindStringSubmatchIndex(line)
	if loc == nil {
		return line, false
	}
	groups := make([]string, len(loc)/2)
	for g := 0; g < len(loc)/2; g++ {
		if loc[2*g] >= 0 && loc[2*g+1] >= 0 {
			groups[g] = line[loc[2*g]:loc[2*g+1]]
		}
	}
	return line[:loc[0]] + sedExpandRepl(cmd.repl, groups[0], groups) + line[loc[1]:], true
}

func sedProg(ctx context.Context, p *proc.Proc) error {
	quiet := false
	var scripts []string
	args := p.Args

	for len(args) > 0 && strings.HasPrefix(args[0], "-") && len(args[0]) > 1 {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			break
		}
		for i := 1; i < len(arg); i++ {
			switch arg[i] {
			case 'n':
				quiet = true
			case 'e':
				if i+1 < len(arg) {
					scripts = append(scripts, arg[i+1:])
					i = len(arg)
				} else if len(args) > 0 {
					scripts = append(scripts, args[0])
					args = args[1:]
				} else {
					return errors.New("sed: option -e requires an argument")
				}
			default:
				return fmt.Errorf("sed: unknown flag -%c", arg[i])
			}
		}
	}

	if len(scripts) == 0 {
		if len(args) == 0 {
			return errors.New("usage: sed [-n] [-e SCRIPT]... [SCRIPT] [FILE...]")
		}
		scripts = append(scripts, args[0])
		args = args[1:]
	}

	cmds, err := parseSedCommands(scripts)
	if err != nil {
		return err
	}

	w := bufio.NewWriter(p.Stdout)
	lineNo := 0
	process := func(r io.Reader) error {
		var werr error
		err := lines(ctx, r, func(l string) bool {
			lineNo++
			cur := l
			deleted := false
			for _, cmd := range cmds {
				if !cmd.addr.match(lineNo, cur) {
					continue
				}
				switch cmd.op {
				case 'd':
					deleted = true
				case 'p':
					_, werr = fmt.Fprintln(w, cur)
				case 's':
					var changed bool
					cur, changed = sedSubstitute(cur, cmd)
					if changed && cmd.printOn {
						_, werr = fmt.Fprintln(w, cur)
					}
				}
				if deleted || werr != nil {
					break
				}
			}
			if werr != nil {
				return false
			}
			if !deleted && !quiet {
				_, werr = fmt.Fprintln(w, cur)
				if werr != nil {
					return false
				}
			}
			return true
		})
		if werr != nil {
			return werr
		}
		return err
	}

	if len(args) == 0 {
		if err := process(p.Stdin); err != nil {
			_ = w.Flush()
			return err
		}
		return w.Flush()
	}

	for _, name := range args {
		if err := ctx.Err(); err != nil {
			_ = w.Flush()
			return err
		}
		if name == "-" {
			if err := process(p.Stdin); err != nil {
				_ = w.Flush()
				return err
			}
			continue
		}
		fp, err := openVFSFile(ctx, p.Dir, name)
		if err != nil {
			_ = w.Flush()
			return err
		}
		perr := process(fp)
		_ = fp.Close()
		if perr != nil {
			_ = w.Flush()
			return perr
		}
	}
	return w.Flush()
}

// --- awk ---

type awkRule struct {
	kind   string // "BEGIN", "END", "ALWAYS", "REGEX", "COND"
	re     *regexp.Regexp
	cond   string
	action string
}

func parseAwkProgram(src string) ([]awkRule, error) {
	s := strings.TrimSpace(src)
	if s == "" {
		return nil, errors.New("awk: empty program")
	}
	var rules []awkRule
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == ';') {
			i++
		}
		if i >= len(s) {
			break
		}
		// Read pattern up to '{' or newline/end.
		patStart := i
		inSlash := false
		for i < len(s) {
			if s[i] == '\\' && inSlash {
				i += 2
				continue
			}
			if s[i] == '/' {
				inSlash = !inSlash
				i++
				continue
			}
			if !inSlash && (s[i] == '{' || s[i] == '\n') {
				break
			}
			i++
		}
		pat := strings.TrimSpace(s[patStart:i])
		action := "print $0"
		if i < len(s) && s[i] == '{' {
			depth := 0
			actStart := i + 1
			inQuote := false
			for i < len(s) {
				if s[i] == '\\' && inQuote {
					i += 2
					continue
				}
				if s[i] == '"' {
					inQuote = !inQuote
				} else if !inQuote {
					if s[i] == '{' {
						depth++
					} else if s[i] == '}' {
						depth--
						if depth == 0 {
							action = strings.TrimSpace(s[actStart:i])
							i++
							break
						}
					}
				}
				i++
			}
			if depth != 0 {
				return nil, errors.New("awk: unmatched '{'")
			}
		}

		var rule awkRule
		rule.action = action
		switch {
		case pat == "":
			rule.kind = "ALWAYS"
		case pat == "BEGIN":
			rule.kind = "BEGIN"
		case pat == "END":
			rule.kind = "END"
		case strings.HasPrefix(pat, "/") && strings.HasSuffix(pat, "/") && len(pat) >= 2:
			re, err := regexp.Compile(pat[1 : len(pat)-1])
			if err != nil {
				return nil, fmt.Errorf("awk: bad regex %s: %w", pat, err)
			}
			rule.kind = "REGEX"
			rule.re = re
		default:
			rule.kind = "COND"
			rule.cond = pat
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

type awkEnv struct {
	line   string
	fields []string
	nr     int
	vars   map[string]float64
	svars  map[string]string
}

func (e *awkEnv) evalExpr(expr string) string {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return ""
	}
	if len(expr) >= 2 && expr[0] == '"' && expr[len(expr)-1] == '"' {
		u, err := strconv.Unquote(expr)
		if err == nil {
			return u
		}
		return expr[1 : len(expr)-1]
	}
	if expr == "$0" {
		return e.line
	}
	if strings.HasPrefix(expr, "$") {
		idx, err := strconv.Atoi(expr[1:])
		if err == nil {
			if idx == 0 {
				return e.line
			}
			if idx >= 1 && idx <= len(e.fields) {
				return e.fields[idx-1]
			}
			return ""
		}
	}
	if expr == "NR" {
		return strconv.Itoa(e.nr)
	}
	if expr == "NF" {
		return strconv.Itoa(len(e.fields))
	}
	if v, ok := e.svars[expr]; ok {
		return v
	}
	if v, ok := e.vars[expr]; ok {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return expr
}

func (e *awkEnv) evalNum(expr string) float64 {
	s := e.evalExpr(expr)
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

func (e *awkEnv) matchCond(cond string) bool {
	for _, op := range []string{"==", "!=", ">=", "<=", ">", "<"} {
		if a, b, ok := strings.Cut(cond, op); ok {
			lhs, rhs := e.evalNum(a), e.evalNum(b)
			switch op {
			case "==":
				return lhs == rhs
			case "!=":
				return lhs != rhs
			case ">=":
				return lhs >= rhs
			case "<=":
				return lhs <= rhs
			case ">":
				return lhs > rhs
			case "<":
				return lhs < rhs
			}
		}
	}
	return e.evalNum(cond) != 0
}

func splitAwkArgs(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && inQuote && i+1 < len(s) {
			cur.WriteByte(c)
			i++
			cur.WriteByte(s[i])
			continue
		}
		if c == '"' {
			inQuote = !inQuote
			cur.WriteByte(c)
			continue
		}
		if c == ',' && !inQuote {
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	if strings.TrimSpace(cur.String()) != "" {
		out = append(out, strings.TrimSpace(cur.String()))
	}
	return out
}

func (e *awkEnv) execAction(action string, w *bufio.Writer) error {
	for _, raw := range strings.Split(action, ";") {
		stmt := strings.TrimSpace(raw)
		if stmt == "" {
			continue
		}
		if stmt == "print" {
			if _, err := fmt.Fprintln(w, e.line); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(stmt, "print ") || strings.HasPrefix(stmt, "print\t") {
			rest := strings.TrimSpace(stmt[5:])
			parts := splitAwkArgs(rest)
			vals := make([]string, len(parts))
			for i, p := range parts {
				vals[i] = e.evalExpr(p)
			}
			if _, err := fmt.Fprintln(w, strings.Join(vals, " ")); err != nil {
				return err
			}
			continue
		}
		if strings.HasSuffix(stmt, "++") {
			name := strings.TrimSpace(strings.TrimSuffix(stmt, "++"))
			e.vars[name]++
			continue
		}
		if name, rhs, ok := strings.Cut(stmt, "+="); ok {
			name = strings.TrimSpace(name)
			e.vars[name] += e.evalNum(rhs)
			continue
		}
		if name, rhs, ok := strings.Cut(stmt, "="); ok {
			name = strings.TrimSpace(name)
			rhs = strings.TrimSpace(rhs)
			if len(rhs) >= 2 && rhs[0] == '"' && rhs[len(rhs)-1] == '"' {
				e.svars[name] = e.evalExpr(rhs)
			} else {
				e.vars[name] = e.evalNum(rhs)
			}
			continue
		}
	}
	return nil
}

func awkProg(ctx context.Context, p *proc.Proc) error {
	sep := ""
	args := p.Args
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && len(args[0]) > 1 {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			break
		}
		if arg == "-F" {
			if len(args) == 0 {
				return errors.New("awk: -F requires a separator")
			}
			sep = args[0]
			args = args[1:]
		} else if strings.HasPrefix(arg, "-F") {
			sep = arg[2:]
		} else {
			return fmt.Errorf("awk: unknown flag %s", arg)
		}
	}
	if len(args) == 0 {
		return errors.New("usage: awk [-F SEP] PROGRAM [FILE...]")
	}

	rules, err := parseAwkProgram(args[0])
	if err != nil {
		return err
	}
	files := args[1:]

	var sepRe *regexp.Regexp
	if len(sep) > 1 {
		sepRe, err = regexp.Compile(sep)
		if err != nil {
			return fmt.Errorf("awk: bad -F regex %q: %w", sep, err)
		}
	}

	env := &awkEnv{
		vars:  make(map[string]float64),
		svars: make(map[string]string),
	}
	w := bufio.NewWriter(p.Stdout)

	for _, r := range rules {
		if r.kind == "BEGIN" {
			if err := env.execAction(r.action, w); err != nil {
				_ = w.Flush()
				return err
			}
		}
	}

	process := func(rd io.Reader) error {
		var werr error
		err := lines(ctx, rd, func(l string) bool {
			env.nr++
			env.line = l
			switch {
			case sep == "":
				env.fields = strings.Fields(l)
			case sepRe != nil:
				env.fields = sepRe.Split(l, -1)
			default:
				env.fields = strings.Split(l, sep)
			}
			for _, r := range rules {
				match := false
				switch r.kind {
				case "ALWAYS":
					match = true
				case "REGEX":
					match = r.re.MatchString(l)
				case "COND":
					match = env.matchCond(r.cond)
				}
				if match {
					if werr = env.execAction(r.action, w); werr != nil {
						return false
					}
				}
			}
			return true
		})
		if werr != nil {
			return werr
		}
		return err
	}

	if len(files) == 0 {
		if err := process(p.Stdin); err != nil {
			_ = w.Flush()
			return err
		}
	} else {
		for _, name := range files {
			if err := ctx.Err(); err != nil {
				_ = w.Flush()
				return err
			}
			if name == "-" {
				if err := process(p.Stdin); err != nil {
					_ = w.Flush()
					return err
				}
				continue
			}
			fp, err := openVFSFile(ctx, p.Dir, name)
			if err != nil {
				_ = w.Flush()
				return err
			}
			perr := process(fp)
			_ = fp.Close()
			if perr != nil {
				_ = w.Flush()
				return perr
			}
		}
	}

	for _, r := range rules {
		if r.kind == "END" {
			if err := env.execAction(r.action, w); err != nil {
				_ = w.Flush()
				return err
			}
		}
	}
	return w.Flush()
}
