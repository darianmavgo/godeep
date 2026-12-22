package v8

import (
	"context"
	"regexp"
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

func compileJSRegExp(pattern, flags string) *value.JSRegExp {
	jre := &value.JSRegExp{
		Pattern: pattern,
		Flags:   flags,
	}
	for i := 0; i < len(flags); i++ {
		switch flags[i] {
		case 'g':
			jre.Global = true
		case 'i':
			jre.IgnoreCase = true
		case 'm':
			jre.Multiline = true
		case 's':
			jre.DotAll = true
		case 'u':
			jre.Unicode = true
		case 'y':
			jre.Sticky = true
		}
	}
	goPat := translateJSRegexToRE2(pattern)
	var prefix strings.Builder
	if jre.IgnoreCase || jre.Multiline || jre.DotAll {
		prefix.WriteString("(?")
		if jre.IgnoreCase {
			prefix.WriteByte('i')
		}
		if jre.Multiline {
			prefix.WriteByte('m')
		}
		if jre.DotAll {
			prefix.WriteByte('s')
		}
		prefix.WriteByte(')')
	}
	re, err := regexp.Compile(prefix.String() + goPat)
	if err != nil {
		if fi, fai := compileLookaheadFallback(goPat, prefix.String()); fi != nil {
			jre.FindIndex = fi
			jre.FindAllIndex = fai
		} else {
			jre.CompileErr = err.Error()
		}
	} else {
		jre.Re = re
	}
	return jre
}

// compileLookaheadFallback handles JS regexes with a positive (?=...) or
// negative (?!...) lookahead that Go's RE2 engine rejects.
func compileLookaheadFallback(pat, flagPrefix string) (func(string) []int, func(string) [][]int) {
	// Find top-level (?=...) or (?!...) outside character classes.
	inClass := false
	laStart, laEnd := -1, -1
	positive := false
	for i := 0; i < len(pat); i++ {
		if pat[i] == '\\' {
			i++
			continue
		}
		if pat[i] == '[' && !inClass {
			inClass = true
			continue
		}
		if pat[i] == ']' && inClass {
			inClass = false
			continue
		}
		if !inClass && i+2 < len(pat) && pat[i] == '(' && pat[i+1] == '?' && (pat[i+2] == '=' || pat[i+2] == '!') {
			positive = pat[i+2] == '='
			laStart = i
			depth := 1
			j := i + 3
			inC := false
			for j < len(pat) && depth > 0 {
				if pat[j] == '\\' {
					j += 2
					continue
				}
				if pat[j] == '[' && !inC {
					inC = true
				} else if pat[j] == ']' && inC {
					inC = false
				} else if !inC {
					if pat[j] == '(' {
						depth++
					} else if pat[j] == ')' {
						depth--
						if depth == 0 {
							laEnd = j
							break
						}
					}
				}
				j++
			}
			break
		}
	}
	if laStart < 0 || laEnd < 0 {
		return nil, nil
	}
	prePat := pat[:laStart]
	innerPat := pat[laStart+3 : laEnd]
	sufPat := pat[laEnd+1:]
	preRe, err := regexp.Compile(flagPrefix + prePat)
	if err != nil {
		return nil, nil
	}
	innerRe, err := regexp.Compile(flagPrefix + `\A(?:` + innerPat + `)`)
	if err != nil {
		return nil, nil
	}
	var sufRe *regexp.Regexp
	if sufPat != "" {
		sufRe, err = regexp.Compile(flagPrefix + `\A(?:` + sufPat + `)`)
		if err != nil {
			return nil, nil
		}
	}
	findAt := func(s string, from int) []int {
		for pos := from; pos <= len(s); {
			loc := preRe.FindStringSubmatchIndex(s[pos:])
			if loc == nil {
				return nil
			}
			mStart := pos + loc[0]
			mid := pos + loc[1]
			matchedLA := innerRe.MatchString(s[mid:])
			if matchedLA == positive {
				if sufRe == nil {
					out := make([]int, len(loc))
					for k := range loc {
						if loc[k] >= 0 {
							out[k] = pos + loc[k]
						} else {
							out[k] = -1
						}
					}
					return out
				}
				sloc := sufRe.FindStringSubmatchIndex(s[mid:])
				if sloc != nil {
					out := make([]int, 0, len(loc)+len(sloc)-2)
					out = append(out, mStart, mid+sloc[1])
					for k := 2; k < len(loc); k++ {
						if loc[k] >= 0 {
							out = append(out, pos+loc[k])
						} else {
							out = append(out, -1)
						}
					}
					for k := 2; k < len(sloc); k++ {
						if sloc[k] >= 0 {
							out = append(out, mid+sloc[k])
						} else {
							out = append(out, -1)
						}
					}
					return out
				}
			}
			if mid > pos {
				pos = mStart + 1
			} else {
				pos++
			}
		}
		return nil
	}
	findFirst := func(s string) []int {
		return findAt(s, 0)
	}
	findAll := func(s string) [][]int {
		var all [][]int
		pos := 0
		for pos <= len(s) {
			loc := findAt(s, pos)
			if loc == nil {
				break
			}
			all = append(all, loc)
			if loc[1] > pos {
				pos = loc[1]
			} else {
				pos++
			}
		}
		return all
	}
	return findFirst, findAll
}

// translateJSRegexToRE2 converts common ECMAScript regex syntax to Go RE2.
func translateJSRegexToRE2(pat string) string {
	var b strings.Builder
	b.Grow(len(pat))
	inClass := false
	for i := 0; i < len(pat); i++ {
		ch := pat[i]
		if ch == '\\' && i+1 < len(pat) {
			next := pat[i+1]
			switch next {
			case '/':
				b.WriteByte('/')
				i++
				continue
			case 'u':
				if i+2 < len(pat) && pat[i+2] == '{' {
					end := strings.IndexByte(pat[i+3:], '}')
					if end > 0 {
						b.WriteString(`\x{`)
						b.WriteString(pat[i+3 : i+3+end])
						b.WriteByte('}')
						i += 3 + end
						continue
					}
				} else if i+6 <= len(pat) {
					b.WriteString(`\x{`)
					b.WriteString(pat[i+2 : i+6])
					b.WriteByte('}')
					i += 5
					continue
				}
			case 'c':
				if i+2 < len(pat) {
					c := pat[i+2]
					b.WriteString(`\x`)
					v := c % 32
					const hex = "0123456789abcdef"
					b.WriteByte(hex[v>>4])
					b.WriteByte(hex[v&0xf])
					i += 2
					continue
				}
			case '0':
				if i+2 >= len(pat) || pat[i+2] < '0' || pat[i+2] > '9' {
					b.WriteString(`\x00`)
					i++
					continue
				}
			}
			b.WriteByte('\\')
			b.WriteByte(next)
			i++
			continue
		}
		if ch == '[' && !inClass {
			// Empty negated class [^] matches any char including newline in JS
			if i+2 < len(pat) && pat[i+1] == '^' && pat[i+2] == ']' {
				b.WriteString(`[\s\S]`)
				i += 2
				continue
			}
			inClass = true
			b.WriteByte(ch)
			continue
		}
		if ch == ']' && inClass {
			inClass = false
			b.WriteByte(ch)
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

// NewRegExp constructs a JS RegExp object for pattern and flags.
func (iso *Isolate) NewRegExp(pattern, flags string) (value.Value, error) {
	obj := value.NewObject(iso.shapes, iso.regExpProto)
	obj.RegExpData = compileJSRegExp(pattern, flags)
	return value.FromObject(obj), nil
}

func (iso *Isolate) execRegExp(jre *value.JSRegExp, s string) value.Value {
	if jre == nil || (jre.Re == nil && jre.FindIndex == nil) {
		return value.Null()
	}
	start := 0
	if jre.Global || jre.Sticky {
		start = jre.LastIndex
		if start < 0 {
			start = 0
		}
		if start > len(s) {
			jre.LastIndex = 0
			return value.Null()
		}
	}
	var loc []int
	if jre.Re != nil {
		loc = jre.Re.FindStringSubmatchIndex(s[start:])
	} else {
		loc = jre.FindIndex(s[start:])
	}
	if loc == nil {
		if jre.Global || jre.Sticky {
			jre.LastIndex = 0
		}
		return value.Null()
	}
	if jre.Sticky && loc[0] != 0 {
		jre.LastIndex = 0
		return value.Null()
	}
	matchStart := start + loc[0]
	matchEnd := start + loc[1]
	if jre.Global || jre.Sticky {
		jre.LastIndex = matchEnd
	}
	numGroups := len(loc) / 2
	elems := make([]value.Value, numGroups)
	for i := 0; i < numGroups; i++ {
		gs, ge := loc[2*i], loc[2*i+1]
		if gs < 0 || ge < 0 {
			elems[i] = value.Undefined()
		} else {
			elems[i] = value.FromString(s[start+gs : start+ge])
		}
	}
	arr := value.NewArray(elems, iso.arrProto)
	arr.Props = value.NewObject(iso.shapes, iso.objProto)
	arr.Props.Set("index", value.Smi(int32(value.UTF16Len(s[:matchStart]))))
	arr.Props.Set("input", value.FromString(s))
	return value.FromArray(arr)
}

func (iso *Isolate) installRegExp() {
	rp := iso.regExpProto

	rp.Set("test", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.RegExpData == nil {
			return value.FromBool(false), nil
		}
		s := ""
		if len(args) > 0 {
			s = args[0].ToString()
		}
		res := iso.execRegExp(this.Obj.RegExpData, s)
		return value.FromBool(res.Kind != value.KindNull), nil
	}))

	rp.Set("exec", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.RegExpData == nil {
			return value.Null(), nil
		}
		s := ""
		if len(args) > 0 {
			s = args[0].ToString()
		}
		return iso.execRegExp(this.Obj.RegExpData, s), nil
	}))

	rp.Set("toString", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind == value.KindObject && this.Obj != nil && this.Obj.RegExpData != nil {
			pat := this.Obj.RegExpData.Pattern
			if pat == "" {
				pat = "(?:)"
			}
			return value.FromString("/" + pat + "/" + this.Obj.RegExpData.Flags), nil
		}
		return value.FromString("/(?:)/"), nil
	}))

	reCtor := iso.newNativeCtor("RegExp", rp, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		pat := ""
		flags := ""
		if len(args) > 0 {
			if args[0].Kind == value.KindObject && args[0].Obj != nil && args[0].Obj.RegExpData != nil {
				pat = args[0].Obj.RegExpData.Pattern
				flags = args[0].Obj.RegExpData.Flags
			} else if args[0].Kind != value.KindUndefined {
				pat = args[0].ToString()
			}
		}
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			flags = args[1].ToString()
		}
		obj := value.NewObject(iso.shapes, rp)
		if this.Kind == value.KindObject && this.Obj != nil {
			obj = this.Obj
		}
		obj.RegExpData = compileJSRegExp(pat, flags)
		return value.FromObject(obj), nil
	})
	iso.global.Set("RegExp", value.FromFunc(reCtor))
}

// expandJSReplacement expands $&, $$, $`, $', $1..$99 in a JS replacement string.
func expandJSReplacement(tpl, full string, loc []int) string {
	if !strings.ContainsRune(tpl, '$') {
		return tpl
	}
	var b strings.Builder
	matchStart, matchEnd := loc[0], loc[1]
	numGroups := len(loc) / 2
	for i := 0; i < len(tpl); i++ {
		if tpl[i] != '$' || i+1 >= len(tpl) {
			b.WriteByte(tpl[i])
			continue
		}
		next := tpl[i+1]
		switch {
		case next == '$':
			b.WriteByte('$')
			i++
		case next == '&':
			b.WriteString(full[matchStart:matchEnd])
			i++
		case next == '`':
			b.WriteString(full[:matchStart])
			i++
		case next == '\'':
			b.WriteString(full[matchEnd:])
			i++
		case next >= '0' && next <= '9':
			idx := int(next - '0')
			adv := 1
			if i+2 < len(tpl) && tpl[i+2] >= '0' && tpl[i+2] <= '9' {
				two := idx*10 + int(tpl[i+2]-'0')
				if two < numGroups && two > 0 {
					idx = two
					adv = 2
				}
			}
			if idx > 0 && idx < numGroups {
				gs, ge := loc[2*idx], loc[2*idx+1]
				if gs >= 0 && ge >= 0 {
					b.WriteString(full[gs:ge])
				}
				i += adv
			} else {
				b.WriteByte('$')
			}
		default:
			b.WriteByte('$')
		}
	}
	return b.String()
}

func (iso *Isolate) stringMatch(s string, arg value.Value) value.Value {
	var jre *value.JSRegExp
	if arg.Kind == value.KindObject && arg.Obj != nil && arg.Obj.RegExpData != nil {
		jre = arg.Obj.RegExpData
	} else {
		pat := ""
		if arg.Kind != value.KindUndefined {
			pat = arg.ToString()
		}
		jre = compileJSRegExp(pat, "")
	}
	if jre.Re == nil {
		return value.Null()
	}
	if jre.Global {
		jre.LastIndex = 0
		matches := jre.Re.FindAllString(s, -1)
		if len(matches) == 0 {
			return value.Null()
		}
		elems := make([]value.Value, len(matches))
		for i, m := range matches {
			elems[i] = value.FromString(m)
		}
		return value.FromArray(value.NewArray(elems, iso.arrProto))
	}
	return iso.execRegExp(jre, s)
}

func (iso *Isolate) stringMatchAll(s string, arg value.Value) (value.Value, error) {
	var jre *value.JSRegExp
	if arg.Kind == value.KindObject && arg.Obj != nil && arg.Obj.RegExpData != nil {
		jre = arg.Obj.RegExpData
		if !jre.Global {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "String.prototype.matchAll called with a non-global RegExp argument")}
		}
	} else {
		pat := ""
		if arg.Kind != value.KindUndefined {
			pat = arg.ToString()
		}
		jre = compileJSRegExp(pat, "g")
	}
	var results []value.Value
	if jre.Re != nil {
		locs := jre.Re.FindAllStringSubmatchIndex(s, -1)
		for _, loc := range locs {
			n := len(loc) / 2
			elems := make([]value.Value, n)
			for i := 0; i < n; i++ {
				if loc[2*i] < 0 {
					elems[i] = value.Undefined()
				} else {
					elems[i] = value.FromString(s[loc[2*i]:loc[2*i+1]])
				}
			}
			results = append(results, value.FromArray(value.NewArray(elems, iso.arrProto)))
		}
	}
	return value.FromArray(value.NewArray(results, iso.arrProto)), nil
}

func (iso *Isolate) stringSearch(s string, arg value.Value) value.Value {
	var jre *value.JSRegExp
	if arg.Kind == value.KindObject && arg.Obj != nil && arg.Obj.RegExpData != nil {
		jre = arg.Obj.RegExpData
	} else {
		pat := ""
		if arg.Kind != value.KindUndefined {
			pat = arg.ToString()
		}
		jre = compileJSRegExp(pat, "")
	}
	if jre.Re == nil {
		return value.Smi(-1)
	}
	loc := jre.Re.FindStringIndex(s)
	if loc == nil {
		return value.Smi(-1)
	}
	return value.Smi(int32(loc[0]))
}

func (iso *Isolate) stringReplace(ctx context.Context, s string, searchVal, replVal value.Value, replaceAll bool) (value.Value, error) {
	isFn := replVal.Kind == value.KindFunction || replVal.Kind == value.KindNative
	if searchVal.Kind == value.KindObject && searchVal.Obj != nil && searchVal.Obj.RegExpData != nil {
		jre := searchVal.Obj.RegExpData
		if jre.Re == nil {
			return value.FromString(s), nil
		}
		limit := 1
		if jre.Global || replaceAll {
			limit = -1
			jre.LastIndex = 0
		}
		locs := jre.Re.FindAllStringSubmatchIndex(s, limit)
		if len(locs) == 0 {
			return value.FromString(s), nil
		}
		var b strings.Builder
		last := 0
		for _, loc := range locs {
			b.WriteString(s[last:loc[0]])
			if isFn {
				numGroups := len(loc) / 2
				cbArgs := make([]value.Value, 0, numGroups+2)
				for i := 0; i < numGroups; i++ {
					if loc[2*i] < 0 {
						cbArgs = append(cbArgs, value.Undefined())
					} else {
						cbArgs = append(cbArgs, value.FromString(s[loc[2*i]:loc[2*i+1]]))
					}
				}
				cbArgs = append(cbArgs, value.Smi(int32(loc[0])), value.FromString(s))
				res, err := iso.Call(ctx, replVal, value.Undefined(), cbArgs)
				if err != nil {
					return value.Undefined(), err
				}
				b.WriteString(res.ToString())
			} else {
				b.WriteString(expandJSReplacement(replVal.ToString(), s, loc))
			}
			last = loc[1]
		}
		b.WriteString(s[last:])
		return value.FromString(b.String()), nil
	}
	// String search
	needle := searchVal.ToString()
	if !isFn {
		repl := replVal.ToString()
		if replaceAll {
			return value.FromString(strings.ReplaceAll(s, needle, repl)), nil
		}
		idx := strings.Index(s, needle)
		if idx < 0 {
			return value.FromString(s), nil
		}
		loc := []int{idx, idx + len(needle)}
		return value.FromString(s[:idx] + expandJSReplacement(repl, s, loc) + s[idx+len(needle):]), nil
	}
	// String search with function replacer
	if !replaceAll {
		idx := strings.Index(s, needle)
		if idx < 0 {
			return value.FromString(s), nil
		}
		res, err := iso.Call(ctx, replVal, value.Undefined(), []value.Value{
			value.FromString(needle), value.Smi(int32(idx)), value.FromString(s),
		})
		if err != nil {
			return value.Undefined(), err
		}
		return value.FromString(s[:idx] + res.ToString() + s[idx+len(needle):]), nil
	}
	var b strings.Builder
	pos := 0
	for {
		idx := strings.Index(s[pos:], needle)
		if idx < 0 {
			b.WriteString(s[pos:])
			break
		}
		abs := pos + idx
		b.WriteString(s[pos:abs])
		res, err := iso.Call(ctx, replVal, value.Undefined(), []value.Value{
			value.FromString(needle), value.Smi(int32(abs)), value.FromString(s),
		})
		if err != nil {
			return value.Undefined(), err
		}
		b.WriteString(res.ToString())
		pos = abs + len(needle)
		if len(needle) == 0 {
			if pos < len(s) {
				b.WriteByte(s[pos])
				pos++
			} else {
				break
			}
		}
	}
	return value.FromString(b.String()), nil
}

func (iso *Isolate) stringSplit(s string, sepVal value.Value, limit int) value.Value {
	if sepVal.Kind == value.KindUndefined {
		return value.FromArray(value.NewArray([]value.Value{value.FromString(s)}, iso.arrProto))
	}
	if sepVal.Kind == value.KindObject && sepVal.Obj != nil && sepVal.Obj.RegExpData != nil {
		jre := sepVal.Obj.RegExpData
		if jre.Re == nil && jre.FindAllIndex == nil {
			return value.FromArray(value.NewArray([]value.Value{value.FromString(s)}, iso.arrProto))
		}
		var locs [][]int
		if jre.Re != nil {
			locs = jre.Re.FindAllStringSubmatchIndex(s, -1)
		} else {
			locs = jre.FindAllIndex(s)
		}
		var out []value.Value
		last := 0
		for _, loc := range locs {
			if limit >= 0 && len(out) >= limit {
				break
			}
			out = append(out, value.FromString(s[last:loc[0]]))
			// Include captured groups per ECMAScript spec
			for g := 1; g < len(loc)/2; g++ {
				if limit >= 0 && len(out) >= limit {
					break
				}
				if loc[2*g] < 0 {
					out = append(out, value.Undefined())
				} else {
					out = append(out, value.FromString(s[loc[2*g]:loc[2*g+1]]))
				}
			}
			last = loc[1]
		}
		if limit < 0 || len(out) < limit {
			out = append(out, value.FromString(s[last:]))
		}
		return value.FromArray(value.NewArray(out, iso.arrProto))
	}
	sep := sepVal.ToString()
	parts := strings.Split(s, sep)
	if limit >= 0 && limit < len(parts) {
		parts = parts[:limit]
	}
	elems := make([]value.Value, len(parts))
	for i, p := range parts {
		elems[i] = value.FromString(p)
	}
	return value.FromArray(value.NewArray(elems, iso.arrProto))
}
