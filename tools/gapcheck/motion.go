package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// motionPages ask what each property is on its way from one value to another,
// a quarter of the time in: in a transition, and in an animation. The values
// are those that saved sites give it most, then its keywords and a few others.
func motionPages(src string, u usage) ([]page, error) {
	props, err := readProperties(filepath.Join(src, "third_party/blink/renderer/core/css/css_properties.json5"))
	if err != nil {
		return nil, err
	}
	used := map[string][]string{}
	for _, d := range u.most("css ") {
		name, value, _ := strings.Cut(d, ": ")
		used[name] = append(used[name], strings.TrimSpace(strings.TrimSuffix(value, "!important")))
	}
	var all [][3]string
	for _, p := range props {
		if strings.HasPrefix(p.name, "animation") || strings.HasPrefix(p.name, "transition") || p.name == "all" {
			continue
		}
		for _, w := range ways(used[p.name], p.keywords) {
			all = append(all, [3]string{p.name, w[0], w[1]})
		}
	}
	var out []page
	for i := 0; i < len(all); i += 250 {
		b, err := json.Marshal(all[i:min(len(all), i+250)])
		if err != nil {
			return nil, err
		}
		list := strings.ReplaceAll(string(b), "</", `<\/`)
		out = append(out, page{ID: fmt.Sprintf("motion-%03d", i/250), HTML: strings.Replace(motionPage, "LIST", list, 1), Limit: 40 * time.Second})
	}
	return out, nil
}

// ways are the pairs of values to go between: each of a few to the next.
func ways(used, keywords []string) (out [][2]string) {
	var values []string
	seen := map[string]bool{}
	take := func(from []string, most int) {
		for _, v := range from {
			if most == 0 {
				return
			}
			if v = strings.TrimSpace(v); v != "" && !seen[v] && !strings.Contains(v, "var(") {
				seen[v] = true
				values = append(values, v)
				most--
			}
		}
	}
	take(used, 6)
	take(keywords, 3)
	take([]string{"10px", "50%", "2", "red", "currentcolor", "calc(10px + 5%)", "1em"}, 7)
	for i := 1; i < len(values); i++ {
		out = append(out, [2]string{values[i-1], values[i]})
	}
	return out
}

const motionPage = `<!doctype html><meta charset=utf-8><title>motion</title>
<style>html{font:16px/20px Arial}#in{width:400px;height:300px;position:relative}</style><div id=in></div>
<script>
var out = {}, box = document.getElementById("in"), all = LIST.filter(([p, a, b]) => CSS.supports(p, a) && CSS.supports(p, b));
var rules = document.createElement("style");
rules.textContent = all.map(([p, a, b], i) => "@keyframes k" + i + "{from{" + p + ":" + a + "}to{" + p + ":" + b + "}}").join("\n");
document.head.append(rules);
all.forEach(([p, a, b], i) => {
  const t = document.createElement("div"), k = document.createElement("div");
  box.append(t, k);
  t.style.setProperty(p, a);
  getComputedStyle(t).getPropertyValue(p);
  t.style.transition = "all 100s linear -25s";
  t.style.setProperty(p, b);
  k.style.animation = "k" + i + " 100s linear -25s";
  out[p + ": " + a + " to " + b] = [getComputedStyle(t).getPropertyValue(p), getComputedStyle(k).getPropertyValue(p)].join("\n");
  t.remove(); k.remove();
});
var __done = JSON.stringify(out);
</script>`

// motionKind sorts differences: transitions first, which sites have most.
func motionKind(g gap) string {
	w, a := strings.SplitN(g.Want, "\n", 2), strings.SplitN(g.Got, "\n", 2)
	switch {
	case len(a) != 2 || len(w) != 2:
		return "0no answer"
	case w[0] != a[0]:
		return "1a transition"
	}
	return "2an animation"
}
