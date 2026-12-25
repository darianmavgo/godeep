package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// cssPages ask of declarations what comes of them: whether they are taken, how
// the style reads back and what is computed.
//
// The declarations are those that at least two saved sites have, and for each
// property that Chromium knows its keywords and a few values of every kind.
func cssPages(src string, u usage) ([]page, error) {
	props, err := readProperties(filepath.Join(src, "third_party/blink/renderer/core/css/css_properties.json5"))
	if err != nil {
		return nil, err
	}
	var all [][2]string
	seen := map[string]bool{}
	add := func(name, value string) {
		if k := name + ": " + value; !seen[k] {
			seen[k] = true
			all = append(all, [2]string{name, value})
		}
	}
	for _, d := range u.most("css ") {
		name, value, _ := strings.Cut(d, ": ")
		add(name, value)
	}
	for _, p := range props {
		for _, k := range p.keywords {
			add(p.name, k)
		}
		for _, v := range someValues {
			add(p.name, v)
		}
	}
	return declarationPages("css", all)
}

func declarationPages(suite string, all [][2]string) ([]page, error) {
	var out []page
	for i := 0; i < len(all); i += 400 {
		b, err := json.Marshal(all[i:min(len(all), i+400)])
		if err != nil {
			return nil, err
		}
		list := strings.ReplaceAll(string(b), "</", `<\/`)
		out = append(out, page{ID: fmt.Sprintf("%s-%03d", suite, i/400), HTML: strings.Replace(cssPage, "LIST", list, 1), Limit: 40 * time.Second})
	}
	return out, nil
}

// testValue is a call in a web platform test that says what a property takes or refuses.
var testValue = regexp.MustCompile("test_(?:in)?valid_value\\(\\s*(?:\"([a-z-]+)\"|'([a-z-]+)')\\s*,\\s*(?:\"([^\"\\\\\n]*)\"|'([^'\\\\\n]*)')")

// valuePages ask the same of the values in the web platform tests of the parser: those that
// their authors thought of, valid and not.
func valuePages(dir string) ([]page, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*", "parsing", "*.html"))
	if err != nil {
		return nil, err
	}
	var all [][2]string
	seen := map[[2]string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		for _, m := range testValue.FindAllStringSubmatch(string(b), -1) {
			if d := [2]string{m[1] + m[2], m[3] + m[4]}; d[1] != "" && !seen[d] {
				seen[d] = true
				all = append(all, d)
			}
		}
	}
	return declarationPages("values", all)
}

var someValues = []string{"inherit", "initial", "unset", "0", "10px", "-5px", "1.5", "2", "50%", "auto", "none", "normal", "red", "#12345680", "currentcolor",
	"calc(10px + 5%)", "calc(1px * 3)", "min(10px, 2em)", "1em", "2rem", "10vw", "1s", "45deg", "10px 20px", "1px 2px 3px 4px", "a b", "\"text\"", "1fr", "10", "10PX", "nonsense"}

const cssPage = `<!doctype html><meta charset=utf-8><title>css</title>
<style>html{font:16px/20px Arial}#in{width:400px;height:300px;position:relative}</style><div id=in></div>
<script>
var out = {}, box = document.getElementById("in");
for (const [name, value] of LIST) {
  const el = document.createElement("div");
  box.appendChild(el);
  let a;
  try {
    el.style.setProperty(name, value);
    const taken = el.style.length > 0, computed = getComputedStyle(el).getPropertyValue(name);
    a = [taken ? "taken" : "refused", el.style.cssText, computed];
  } catch (e) { a = ["error", String(e), ""]; }
  out[name + ": " + value] = a.join("\n");
  el.remove();
}
var __done = JSON.stringify(out);
</script>`

type cssProperty struct {
	name     string
	keywords []string
}

var (
	propName    = regexp.MustCompile(`(?m)^      name: "([a-z-]+)"`)
	keywordList = regexp.MustCompile(`(?s)\n      keywords: \[(.*?)\]`)
	quotedWord  = regexp.MustCompile(`"([^"]+)"`)
)

// readProperties reads Chromium's list of CSS properties, without those that
// are its own or not for pages.
func readProperties(file string) (out []cssProperty, err error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	for _, block := range strings.Split(string(b), "\n    {\n") {
		m := propName.FindStringSubmatch(block)
		if m == nil || strings.HasPrefix(m[1], "-internal-") || strings.Contains(block, "is_descriptor: true") && !strings.Contains(block, "is_property: true") {
			continue
		}
		p := cssProperty{name: m[1]}
		if k := keywordList.FindStringSubmatch(block); k != nil {
			for _, w := range quotedWord.FindAllStringSubmatch(k[1], -1) {
				if !strings.HasPrefix(w[1], "-internal-") {
					p.keywords = append(p.keywords, w[1])
				}
			}
		}
		out = append(out, p)
	}
	if len(out) < 400 {
		return nil, fmt.Errorf("%s: only %d properties read", file, len(out))
	}
	return out, nil
}

// cssKind sorts differences: the parser's come first, then what is computed,
// then how a style is written when a script reads it.
func cssKind(g gap) string {
	w, a := strings.SplitN(g.Want, "\n", 3), strings.SplitN(g.Got, "\n", 3)
	switch {
	case len(a) != 3 || a[0] == "error":
		return "0no answer"
	case w[0] == "taken" && a[0] != "taken":
		return "1Gomium refuses a declaration that Chromium takes"
	case w[0] != a[0]:
		return "2Gomium takes a declaration that Chromium refuses"
	case w[2] != a[2]:
		return "3another computed value"
	}
	return "4only written differently in the style"
}

// memberKind does so for members.
func memberKind(g gap) string {
	threw := func(s string) string {
		if rest, ok := strings.CutPrefix(s, "throws "); ok {
			name, _, _ := strings.Cut(rest, ":")
			return name
		}
		return ""
	}
	w, a := threw(g.Want), threw(g.Got)
	switch {
	case g.Got == "missing" || g.Got == "(no answer)" || strings.HasPrefix(g.Got, "typeof"):
		return "0missing"
	case w == "" && a != "":
		return "1Gomium throws and Chromium doesn't"
	case w == "" && a == "":
		return "2another value"
	case a == "":
		return "3Chromium throws and Gomium doesn't"
	case w != a:
		return "4another kind of error"
	}
	return "5another text of the error"
}
