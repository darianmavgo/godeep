package css

import (
	"strconv"
	"strings"
	"sync/atomic"
)

// unlayered is the place of rules outside any @layer, after all layers.
const unlayered = 0xfff

var unnamedLayers atomic.Int64

// layerNames reads what stands between @layer and its block or semicolon.
func layerNames(prelude string) []string {
	var out []string
	for _, n := range strings.Split(prelude, ",") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// unnamedLayer is the name of a layer without one, which no other has.
func unnamedLayer() string { return " " + strconv.FormatInt(unnamedLayers.Add(1), 10) }

// orderLayers returns the names of the layers of rules, the weakest first: in
// the order in which they are first named, and those in a layer before what
// is in that layer itself. A layer that is only named where the media doesn't match
// isn't there. on is nil if all are to count.
func orderLayers(rules []Rule, on *Screen) []string {
	type node struct {
		name string
		kids []*node
	}
	var root node
	known := map[string]*node{"": &root}
	var find func(name string) *node
	find = func(name string) *node {
		if n := known[name]; n != nil {
			return n
		}
		parent := &root
		if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
			parent = find(name[:dot])
		}
		n := &node{name: name}
		known[name] = n
		parent.kids = append(parent.kids, n)
		return n
	}
	last := ""
	matches := map[string]bool{"": true}
	for i := range rules {
		if l := rules[i].Layer; l != last && known[l] == nil {
			if m := rules[i].Media; on != nil {
				is, ok := matches[m]
				if !ok {
					is = on.Matches(m)
					matches[m] = is
				}
				if !is {
					continue
				}
			}
			find(l)
			last = l
		}
	}
	var out []string
	var walk func(n *node)
	walk = func(n *node) {
		for _, k := range n.kids {
			walk(k)
			out = append(out, k.name)
		}
	}
	walk(&root)
	return out
}

// placeLayers notes in rules where their layers stand.
func placeLayers(rules []Rule, on *Screen) []string {
	any := false
	for i := range rules {
		rules[i].place, rules[i].moves = unlayered, rules[i].hasSeldom()
		any = any || rules[i].Layer != ""
	}
	if !any {
		return nil
	}
	names := orderLayers(rules, on)
	at := make(map[string]uint16, len(names))
	for i, n := range names {
		at[n] = uint16(min(i+1, unlayered-1))
	}
	for i := range rules {
		if l := rules[i].Layer; l != "" {
			rules[i].place = at[l]
		}
	}
	return names
}
