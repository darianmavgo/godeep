package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"
)

// node is an element of a small page, or text.
type node struct {
	Tag   string
	Style []string
	Text  string
	Kids  []*node
}

func (n *node) write(b *strings.Builder) {
	if n.Tag == "" {
		b.WriteString(html.EscapeString(n.Text))
		return
	}
	b.WriteString("<" + n.Tag)
	if len(n.Style) > 0 {
		b.WriteString(` style="` + html.EscapeString(strings.Join(n.Style, "; ")) + `"`)
	}
	b.WriteString(">")
	if n.Tag == "input" || n.Tag == "img" || n.Tag == "br" {
		return
	}
	for _, k := range n.Kids {
		k.write(b)
	}
	b.WriteString("</" + n.Tag + ">")
}

func (n *node) String() string {
	var b strings.Builder
	n.write(&b)
	return b.String()
}

func (n *node) clone() *node {
	c := &node{Tag: n.Tag, Text: n.Text, Style: slices.Clone(n.Style)}
	for _, k := range n.Kids {
		c.Kids = append(c.Kids, k.clone())
	}
	return c
}

// laidOut are the properties that small pages use, with how likely each is.
var laidOut = map[string]int{
	"display": 12, "position": 4, "float": 3, "clear": 1, "width": 9, "height": 7, "min-width": 3, "max-width": 4, "min-height": 3, "max-height": 2,
	"margin": 5, "margin-top": 2, "margin-left": 2, "margin-bottom": 2, "margin-right": 1, "padding": 5, "padding-left": 2, "padding-top": 2, "border": 3, "border-top": 1, "box-sizing": 3,
	"flex": 5, "flex-direction": 4, "flex-wrap": 3, "flex-grow": 2, "flex-shrink": 2, "flex-basis": 2, "align-items": 5, "align-self": 3, "align-content": 2, "justify-content": 5, "justify-items": 2, "justify-self": 2, "place-items": 1,
	"gap": 3, "row-gap": 1, "column-gap": 1, "order": 1, "grid-template-columns": 4, "grid-template-rows": 2, "grid-auto-flow": 1, "grid-auto-rows": 1, "grid-column": 2, "grid-row": 2, "grid-area": 1, "grid-gap": 1,
	"overflow": 3, "vertical-align": 4, "white-space": 3, "line-height": 4, "font-size": 4, "text-align": 3, "text-indent": 1, "letter-spacing": 1, "word-break": 1, "overflow-wrap": 1, "top": 2, "left": 2, "right": 2, "bottom": 2, "inset": 1,
	"aspect-ratio": 2, "columns": 1, "column-count": 1, "direction": 1, "transform": 1, "table-layout": 1, "border-collapse": 1, "border-spacing": 1, "margin-inline": 1, "padding-inline": 1, "margin-block": 1, "inset-inline-start": 1, "writing-mode": 1, "text-transform": 1, "zoom": 1, "contain": 1,
}

type choice struct {
	decl  string
	sites int
}

// maker makes small pages up from declarations that the saved sites use most.
type pageMaker struct {
	r      *rand.Rand
	names  []string
	total  int
	values map[string][]choice
}

func newPageMaker(u usage, seed uint64) *pageMaker {
	m := &pageMaker{r: rand.New(rand.NewPCG(seed, 162)), values: map[string][]choice{}}
	for _, d := range u.most("css ") {
		name, value, _ := strings.Cut(d, ": ")
		if laidOut[name] == 0 || len(m.values[name]) >= 24 || strings.HasPrefix(value, "-moz") || strings.HasPrefix(value, "-ms") || strings.ContainsAny(value, "%") && name == "zoom" {
			continue
		}
		m.values[name] = append(m.values[name], choice{d, u["css "+d]})
	}
	for _, name := range slices.Sorted(maps.Keys(laidOut)) {
		if len(m.values[name]) > 0 {
			m.names = append(m.names, name)
			m.total += laidOut[name]
		}
	}
	return m
}

func (m *pageMaker) declaration() string {
	n := m.r.IntN(m.total)
	for _, name := range m.names {
		if n -= laidOut[name]; n < 0 {
			l := m.values[name]
			return l[int(float64(len(l))*math.Pow(m.r.Float64(), 1.6))].decl // the common ones more often
		}
	}
	panic("unreachable")
}

var someTags = []string{"div", "div", "div", "div", "div", "span", "span", "a", "p", "section", "button", "input", "ul", "li", "h2", "label", "img", "b", "table", "td", "textarea", "select", "br"}
var someTexts = []string{"X", "XX XXX", "XXXX X XX XXXXX XX", "XXX XX XXXX XX X XXX XXXXXX XX XXX XX XXXX", "p x\u00c9"}

func (m *pageMaker) node(depth int) *node {
	n := &node{Tag: someTags[m.r.IntN(len(someTags))]}
	seen := map[string]bool{}
	for range m.r.IntN(5) {
		d := m.declaration()
		if name, _, _ := strings.Cut(d, ":"); !seen[name] {
			seen[name] = true
			n.Style = append(n.Style, d)
		}
	}
	if n.Tag == "input" || n.Tag == "img" || n.Tag == "br" || n.Tag == "textarea" || n.Tag == "select" {
		return n
	}
	kids := m.r.IntN(4)
	if depth == 0 {
		kids = 1 + m.r.IntN(3)
	}
	if depth > 3 {
		kids = 0
	}
	for range kids {
		if m.r.IntN(3) == 0 {
			n.Kids = append(n.Kids, &node{Text: someTexts[m.r.IntN(len(someTexts))]})
		} else {
			n.Kids = append(n.Kids, m.node(depth+1))
		}
	}
	if len(n.Kids) == 0 && m.r.IntN(2) == 0 {
		n.Kids = []*node{{Text: someTexts[m.r.IntN(len(someTexts))]}}
	}
	return n
}

const boxesPage = `<!doctype html><meta charset=utf-8><title>boxes</title>
<style>@font-face{font-family:Ahem;src:url(/blink/resources/Ahem.ttf)}
html{font:16px/1.25 Ahem}body{margin:0}button,input,select,textarea{font:16px Ahem}#in{position:absolute;left:0;top:0;width:400px;height:300px}</style><div id=in></div><span style="position:absolute;top:500px">X</span>
<script>
var __done;
document.fonts.load("16px Ahem").then(() => {
  const out = {}, box = document.getElementById("in");
  LIST.forEach((src, i) => {
    box.innerHTML = src;
    out[i] = Array.from(box.querySelectorAll("*"), e => {
      const r = e.getBoundingClientRect();
      return e.localName + " " + [r.x, r.y, r.width, r.height].map(v => Math.round(v * 100) / 100).join(" ");
    }).join("\n");
  });
  out.font = getComputedStyle(document.body).fontFamily + " " + document.querySelector("span[style*='500']").getBoundingClientRect().width;
  __done = JSON.stringify(out);
});
</script>`

// boxAnswers has both browsers lay sources out.
func (c *checker) boxAnswers(name string, src []string, keep bool) (want, got []string, broken map[string]string) {
	const size = 100
	var pages []page
	for i := 0; i < len(src); i += size {
		b, err := json.Marshal(src[i:min(len(src), i+size)])
		check(err)
		pages = append(pages, page{ID: fmt.Sprintf("boxes-%s-%03d", name, i/size), HTML: strings.Replace(boxesPage, "LIST", strings.ReplaceAll(string(b), "</", `<\/`), 1), Limit: 40 * time.Second})
	}
	c.s.add(pages)
	var a map[string]outcome
	if keep {
		a = c.chromium(pages)
	} else {
		a = inChromium(c.s, c.browser(), pages, c.jobs)
	}
	b := inGomium(c.s, pages, c.jobs)
	want, got, broken = make([]string, len(src)), make([]string, len(src)), map[string]string{}
	for i, p := range pages {
		if a[p.ID].Broken != "" || b[p.ID].Broken != "" {
			broken[p.ID] = "Chromium: " + a[p.ID].Broken + ", Gomium: " + b[p.ID].Broken
			continue
		}
		for j := i * size; j < min(len(src), (i+1)*size); j++ {
			want[j], got[j] = a[p.ID].Answers[strconv.Itoa(j%size)], b[p.ID].Answers[strconv.Itoa(j%size)]
		}
	}
	return want, got, broken
}

// offBy is the largest distance between the boxes of two answers, in pixels.
func offBy(want, got string) float64 {
	a, b := strings.Split(want, "\n"), strings.Split(got, "\n")
	if len(a) != len(b) {
		return 9999
	}
	most := 0.0
	for i := range a {
		x, y := strings.Fields(a[i]), strings.Fields(b[i])
		if len(x) != len(y) || len(x) > 0 && x[0] != y[0] {
			return 9999
		}
		for j := 1; j < len(x); j++ {
			v, _ := strconv.ParseFloat(x[j], 64)
			w, _ := strconv.ParseFloat(y[j], 64)
			most = max(most, math.Abs(v-w))
		}
	}
	return most
}

const boxSlack = 0.6 // less is rounding

type boxCase struct {
	page      *node
	want, got string
	size      int // of the parts taken out next
}

// boxes makes n small pages up and compares where every box is. What differs is
// cut down, as long as it still does, to the smallest page that shows it.
func (c *checker) boxes(u usage, seed uint64, n, shrink int) (r *result, small []*boxCase) {
	m := newPageMaker(u, seed)
	cases := make([]*node, n)
	src := make([]string, n)
	for i := range cases {
		cases[i] = &node{Tag: "div", Kids: []*node{m.node(0)}}
		src[i] = cases[i].String()
	}
	want, got, broken := c.boxAnswers(fmt.Sprint("s", seed), src, true)
	r = &result{asked: n, broken: broken}
	var bad []*boxCase
	for i := range cases {
		if want[i] != "" && offBy(want[i], got[i]) <= boxSlack {
			r.same++
		} else if want[i] != "" {
			bad = append(bad, &boxCase{page: cases[i], want: want[i], got: got[i]})
		}
	}
	bad = bad[:min(len(bad), shrink)]
	for _, b := range bad {
		b.size = max(1, parts(b.page)/2)
	}
	for round := 0; round < 25; round++ {
		var src []string
		var of []*boxCase
		var trees []*node
		for _, b := range bad {
			if b.size == 0 {
				continue
			}
			for at := 0; at < parts(b.page); at += b.size {
				t := b.page.clone()
				i := 0
				t = without(t, &i, at, at+b.size)
				if t == nil {
					continue
				}
				src, of, trees = append(src, t.String()), append(of, b), append(trees, t)
			}
		}
		if len(src) == 0 {
			break
		}
		want, got, _ := c.boxAnswers(fmt.Sprintf("r%d", round), src, false)
		found := map[*boxCase]bool{}
		for i, b := range of {
			if !found[b] && want[i] != "" && offBy(want[i], got[i]) > boxSlack {
				found[b] = true
				b.page, b.want, b.got = trees[i], want[i], got[i]
			}
		}
		for _, b := range bad {
			if !found[b] {
				b.size /= 2
			} else {
				b.size = min(b.size, max(1, parts(b.page)/2))
			}
		}
	}
	return r, bad
}

// parts counts what can be taken out of a page: declarations, texts and elements.
func parts(n *node) int {
	c := len(n.Style)
	for _, k := range n.Kids {
		c += 1 + parts(k)
	}
	return c
}

// without takes the parts from up to to out. Of an element that goes, its
// children stay if they are not among them.
func without(n *node, i *int, from, to int) *node {
	var style []string
	for _, d := range n.Style {
		if *i < from || *i >= to {
			style = append(style, d)
		}
		*i++
	}
	n.Style = style
	var kids []*node
	for _, k := range n.Kids {
		goes := *i >= from && *i < to
		*i++
		k = without(k, i, from, to)
		if goes {
			kids = append(kids, k.Kids...)
		} else {
			kids = append(kids, k)
		}
	}
	n.Kids = kids
	return n
}

// sitesOf is how many sites could meet a page: as many as have the rarest of
// its declarations.
func sitesOf(n *node, u usage) int {
	least := u["sites"]
	for _, d := range n.Style {
		least = min(least, u["css "+d])
	}
	for _, k := range n.Kids {
		if k.Tag != "" {
			least = min(least, sitesOf(k, u))
		}
	}
	return least
}

// signature is a page's tags and properties, without the values.
func signature(n *node) string {
	if n.Tag == "" {
		return "text"
	}
	var s []string
	for _, d := range n.Style {
		name, value, _ := strings.Cut(d, ": ")
		if name == "display" || name == "position" || name == "float" {
			name += ":" + value
		}
		s = append(s, name)
	}
	slices.Sort(s)
	out := n.Tag + "{" + strings.Join(s, ",") + "}"
	var kids []string
	for _, k := range n.Kids {
		kids = append(kids, signature(k))
	}
	if len(kids) > 0 {
		out += "(" + strings.Join(kids, " ") + ")"
	}
	return out
}

func writeBoxes(r *result, small []*boxCase, u usage) string {
	type kind struct {
		first *boxCase
		times int
		sites int
	}
	by := map[string]*kind{}
	for _, b := range small {
		s := signature(b.page)
		if by[s] == nil {
			by[s] = &kind{first: b, sites: sitesOf(b.page, u)}
		}
		by[s].times++
	}
	kinds := slices.Collect(maps.Values(by))
	slices.SortFunc(kinds, func(a, b *kind) int {
		return cmp.Or(cmp.Compare(b.times, a.times), cmp.Compare(b.sites, a.sites), strings.Compare(a.first.page.String(), b.first.page.String()))
	})
	var b strings.Builder
	fmt.Fprintf(&b, "%d of %d small pages have all boxes where Chromium has them\n%d of the others cut down, to %d kinds\n", r.same, r.asked, len(small), len(kinds))
	for id, why := range r.broken {
		fmt.Fprintf(&b, "broken: %s: %s\n", id, why)
	}
	for _, k := range kinds {
		fmt.Fprintf(&b, "\n%s\n  %d times; sites %d; off by %.4g px\n    Chromium %s\n    Gomium   %s\n", k.first.page, k.times, k.sites, offBy(k.first.want, k.first.got), flat(k.first.want), flat(k.first.got))
	}
	return b.String()
}
