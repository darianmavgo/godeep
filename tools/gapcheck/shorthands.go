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

var (
	longhandList   = regexp.MustCompile(`(?s)\n      longhands: \[(.*?)\]`)
	shorthandValue = regexp.MustCompile(`test_shorthand_value\(\s*["']([a-z-]+)["']\s*,\s*(?:"([^"\\\n]*)"|'([^'\\\n]*)')`)
)

// readShorthands are the shorthands in Chromium's list of properties, with
// the properties that each sets.
func readShorthands(file string) (map[string][]string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, block := range strings.Split(string(b), "\n    {\n") {
		name, all := propName.FindStringSubmatch(block), longhandList.FindStringSubmatch(block)
		if name == nil || all == nil || strings.HasPrefix(name[1], "-alternative") {
			continue
		}
		for _, w := range quotedWord.FindAllStringSubmatch(all[1], -1) {
			out[name[1]] = append(out[name[1]], w[1])
		}
	}
	if len(out) < 80 {
		return nil, fmt.Errorf("%s: only %d shorthands read", file, len(out))
	}
	return out, nil
}

// shorthandPages ask what an element's style is made of after a script gave it
// a shorthand, and after it changed one of the parts: the values that saved
// sites give it most, and those that the web platform tests do.
func shorthandPages(src string, u usage) ([]page, error) {
	short, err := readShorthands(filepath.Join(src, "third_party/blink/renderer/core/css/css_properties.json5"))
	if err != nil {
		return nil, err
	}
	var all [][2]string
	seen := map[[2]string]bool{}
	many := map[string]int{}
	add := func(name, value string, most int) {
		d := [2]string{name, strings.TrimSpace(value)}
		if short[name] == nil || d[1] == "" || seen[d] || many[name] >= most {
			return
		}
		seen[d] = true
		many[name]++
		all = append(all, d)
	}
	for _, d := range u.most("css ") {
		name, value, _ := strings.Cut(d, ": ")
		add(name, strings.TrimSuffix(value, "!important"), 40)
	}
	files, err := filepath.Glob(filepath.Join(src, "third_party/blink/web_tests/external/wpt/css/*/parsing/*.html"))
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		for _, form := range [...]*regexp.Regexp{shorthandValue, testValue} {
			for _, m := range form.FindAllStringSubmatch(string(b), -1) {
				add(strings.Join(m[1:len(m)-2], ""), m[len(m)-2]+m[len(m)-1], 90)
			}
		}
	}
	names := make([]string, 0, len(short))
	for _, p := range all {
		if many[p[0]] > 0 {
			names, many[p[0]] = append(names, p[0]), 0
		}
	}
	for _, name := range names {
		for _, v := range [...]string{"inherit", "var(--a)", "0", "1px 2px", "red", "nonsense"} {
			add(name, v, 100)
		}
	}
	var out []page
	for i := 0; i < len(all); i += 300 {
		b, err := json.Marshal(all[i:min(len(all), i+300)])
		if err != nil {
			return nil, err
		}
		out = append(out, page{ID: fmt.Sprintf("shorthands-%03d", i/300), HTML: strings.Replace(shorthandPage, "LIST", strings.ReplaceAll(string(b), "</", `<\/`), 1), Limit: 40 * time.Second})
	}
	return out, nil
}

const shorthandPage = `<!doctype html><meta charset=utf-8><title>shorthands</title>
<div id=in></div>
<script>
var out = {}, el = document.getElementById("in"), s = el.style;
for (const [name, value] of LIST) {
  let a;
  try {
    s.cssText = "";
    s.setProperty(name, value);
    const parts = [...s];
    a = [parts.map((p) => p + ": " + s.getPropertyValue(p)).join("; "), name + " is " + s.getPropertyValue(name), s.cssText];
    if (parts.length) {
      s.setProperty(parts[parts.length - 1], "inherit");
      a.push("then " + s.cssText);
      s.removeProperty(name);
      a.push(s.length + " left");
    }
  } catch (e) { a = ["error " + e]; }
  out[name + ": " + value] = a.join("\n");
}
var __done = JSON.stringify(out);
</script>`

// shorthandKind sorts differences by what a script notices first.
func shorthandKind(g gap) string {
	w, a := strings.Split(g.Want, "\n"), strings.Split(g.Got, "\n")
	switch {
	case len(a) < 3 || strings.HasPrefix(a[0], "error"):
		return "0no answer"
	case (w[0] == "") != (a[0] == ""):
		return "1taken by one of them only"
	case w[0] != a[0]:
		return "2other parts"
	case w[1] != a[1]:
		return "3other value of the shorthand"
	case w[2] != a[2]:
		return "4other text of the style"
	}
	return "5other after a part changed"
}
