package main

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// usage is on how many saved sites a thing occurs: a CSS declaration
// ("css display: flex"), a property ("prop display") or a name in scripts
// ("name querySelector"). It tells which gaps matter.
type usage map[string]int

// readUsage counts in the saved sites below dir (docs/os/BrowserLogs.md), or
// takes the counts of an earlier run from file.
func readUsage(dir, file string) (usage, error) {
	u := usage{}
	if b, err := os.ReadFile(file); err == nil {
		return u, json.Unmarshal(b, &u)
	}
	if dir == "" {
		return u, nil
	}
	all, err := filepath.Glob(filepath.Join(dir, "*", "arch", "index.jsonl"))
	if err != nil || len(all) == 0 {
		return nil, fmt.Errorf("no saved sites in %s (%v)", dir, err)
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	room := make(chan struct{}, 3)
	for _, index := range all {
		wg.Go(func() {
			room <- struct{}{}
			defer func() { <-room }()
			has := siteHas(index)
			mu.Lock()
			defer mu.Unlock()
			for k := range has {
				u[k]++
			}
		})
	}
	wg.Wait()
	// What one site alone has is mostly its own names.
	for k, n := range u {
		if n < 2 && !strings.HasPrefix(k, "prop ") {
			delete(u, k)
		}
	}
	u["sites"] = len(all)
	b, err := json.Marshal(u)
	if err != nil {
		return nil, err
	}
	return u, os.WriteFile(file, b, 0o644)
}

var (
	styleTag  = regexp.MustCompile(`(?is)<style[^>]*>(.*?)</style>`)
	scriptTag = regexp.MustCompile(`(?is)<script[^>]*>(.*?)</script>`)
	styleAttr = regexp.MustCompile(`(?i)\sstyle="([^"]*)"`)
	member    = regexp.MustCompile(`\.([A-Za-z][A-Za-z0-9]{2,40})\b`)
	comment   = regexp.MustCompile(`(?s)/\*.*?\*/`)
	property  = regexp.MustCompile(`^-?[a-z][a-z-]*$`)
	spaces    = regexp.MustCompile(`\s+`)
)

func siteHas(index string) map[string]bool {
	has := map[string]bool{}
	f, err := os.Open(index)
	check(err)
	defer f.Close()
	in := bufio.NewScanner(f)
	in.Buffer(nil, 64<<20)
	for in.Scan() {
		var r struct {
			Header http.Header
			Body   string
		}
		if json.Unmarshal(in.Bytes(), &r) != nil || r.Body == "" {
			continue
		}
		kind := r.Header.Get("Content-Type")
		css, js, page := strings.Contains(kind, "css"), strings.Contains(kind, "javascript"), strings.Contains(kind, "html")
		if !css && !js && !page {
			continue
		}
		b, err := os.ReadFile(filepath.Join(filepath.Dir(index), r.Body))
		if err != nil {
			continue
		}
		switch {
		case css:
			declarations(b, has)
		case js:
			names(b, has)
		default:
			for _, m := range styleTag.FindAllSubmatch(b, -1) {
				declarations(m[1], has)
			}
			for _, m := range styleAttr.FindAllSubmatch(b, -1) {
				declarations([]byte("{"+html.UnescapeString(string(m[1]))+"}"), has)
			}
			for _, m := range scriptTag.FindAllSubmatch(b, -1) {
				names(m[1], has)
			}
		}
	}
	return has
}

func names(js []byte, has map[string]bool) {
	for _, m := range member.FindAllSubmatch(js, -1) {
		has["name "+string(m[1])] = true
	}
}

// declarations finds what stands in the innermost braces of a sheet.
func declarations(css []byte, has map[string]bool) {
	css = comment.ReplaceAll(css, nil)
	for {
		end := bytes.IndexByte(css, '}')
		if end < 0 {
			return
		}
		block := css[:end]
		if i := bytes.LastIndexByte(block, '{'); i >= 0 {
			block = block[i+1:]
		}
		css = css[end+1:]
		for _, d := range splitOutside(string(block), ';') {
			name, value, ok := strings.Cut(d, ":")
			name = strings.ToLower(strings.TrimSpace(name))
			if !ok || !property.MatchString(name) {
				continue
			}
			value = strings.TrimSpace(spaces.ReplaceAllString(value, " "))
			value = strings.TrimSpace(strings.TrimSuffix(value, "!important"))
			has["prop "+name] = true
			if value == "" || len(value) > 160 || strings.Contains(value, "var(") || strings.Contains(value, "url(") || strings.Contains(value, "env(") {
				continue
			}
			has["css "+name+": "+value] = true
		}
	}
}

// splitOutside splits s at sep, but not in brackets or quotes.
func splitOutside(s string, sep byte) (out []string) {
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == sep && depth <= 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// most lists the keys that begin with prefix, without it, the most used first.
func (u usage) most(prefix string) []string {
	var out []string
	for k := range u {
		if rest, ok := strings.CutPrefix(k, prefix); ok {
			out = append(out, rest)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(cmp.Compare(u[prefix+b], u[prefix+a]), strings.Compare(a, b))
	})
	return out
}
