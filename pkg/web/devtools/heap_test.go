package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// heapFile is a heap snapshot as the Memory panel reads it.
type heapFile struct {
	Snapshot struct {
		NodeCount int `json:"node_count"`
		EdgeCount int `json:"edge_count"`
		Meta      struct {
			NodeFields []string `json:"node_fields"`
			NodeTypes  []any    `json:"node_types"`
			EdgeFields []string `json:"edge_fields"`
			EdgeTypes  []any    `json:"edge_types"`
		}
	}
	Nodes, Edges, Samples []int
	Locations             []int
	Strings               []string
}

// heapIn is the snapshot among events.
func heapIn(t *testing.T, events []string) *heapFile {
	t.Helper()
	var b strings.Builder
	for _, e := range events {
		var m struct {
			Method string
			Params struct{ Chunk string }
		}
		if json.Unmarshal([]byte(e), &m) == nil && m.Method == "HeapProfiler.addHeapSnapshotChunk" {
			b.WriteString(m.Params.Chunk)
		}
	}
	h := &heapFile{}
	if err := json.Unmarshal([]byte(b.String()), h); err != nil {
		t.Fatalf("snapshot of %d bytes: %v", b.Len(), err)
	}
	at := 0 // the panel reads them in Chromium's order
	for _, k := range []string{"snapshot", "nodes", "edges", "trace_function_infos", "trace_tree", "samples", "locations", "scopes", "scope_context_vars", "scope_uses", "strings"} {
		i := strings.Index(b.String()[at:], `"`+k+`":`)
		if i < 0 {
			t.Fatalf("the snapshot has no %s where it belongs", k)
		}
		at += i
	}
	if h.Snapshot.NodeCount*6 != len(h.Nodes) || h.Snapshot.EdgeCount*3 != len(h.Edges) || len(h.Nodes) == 0 {
		t.Fatalf("%d nodes, %d edges, lists of %d and %d", h.Snapshot.NodeCount, h.Snapshot.EdgeCount, len(h.Nodes), len(h.Edges))
	}
	edges, ids := 0, map[int]bool{}
	for i := 0; i < len(h.Nodes); i += 6 {
		edges += h.Nodes[i+4]
		if h.Nodes[i+1] >= len(h.Strings) || ids[h.Nodes[i+2]] {
			t.Fatalf("node %d: %v", i/6, h.Nodes[i:i+6])
		}
		ids[h.Nodes[i+2]] = true
	}
	if edges*3 != len(h.Edges) {
		t.Fatalf("the nodes have %d edges, %d are there", edges, len(h.Edges)/3)
	}
	for i := 0; i < len(h.Edges); i += 3 {
		if to := h.Edges[i+2]; to%6 != 0 || to >= len(h.Nodes) {
			t.Fatalf("edge %d leads to %d", i/3, to)
		}
	}
	return h
}

func (h *heapFile) list(all []any, k int) string { return all[0].([]any)[k].(string) }

// links are the edges of the node at n, as "kind name", to where they lead.
func (h *heapFile) links(n int) map[string]int {
	at := 0
	for i := 0; i < n; i += 6 {
		at += h.Nodes[i+4] * 3
	}
	l := map[string]int{}
	for i := range h.Nodes[n+4] {
		e := h.Edges[at+3*i : at+3*i+3]
		kind, name := h.list(h.Snapshot.Meta.EdgeTypes, e[0]), fmt.Sprint(e[1])
		if kind != "element" && kind != "hidden" {
			name = h.Strings[e[1]]
		}
		l[kind+" "+name] = e[2]
	}
	return l
}

func (h *heapFile) say(n int) string {
	return h.list(h.Snapshot.Meta.NodeTypes, h.Nodes[n]) + " " + h.Strings[h.Nodes[n+1]]
}

func (h *heapFile) id(n int) int { return h.Nodes[n+2] }

// global finds what a global variable of the page has.
func (h *heapFile) global(t *testing.T, name string) int {
	t.Helper()
	for i := 0; i < len(h.Nodes); i += 6 {
		if strings.HasPrefix(h.say(i), "object Window / ") {
			if n, ok := h.links(i)["property "+name]; ok {
				return n
			}
		}
	}
	t.Fatalf("no global %s", name)
	return 0
}

const heapPage = `<!DOCTYPE html><meta charset=utf-8><title>h</title><body><p id=a title="b">x</p><svg><path d="M0 0h9"/></svg><script>
class Shop { #till = {coins: 1}; constructor() { this.name = "Käse 𝒳"; this.items = [1.5, "three", {}]; this[Symbol("s")] = 12n } }
class Branch extends Shop {}
var shop = new Shop(), branch = new Branch();
var map = new Map([["k", shop]]), set = new Set([shop]), ref = new WeakRef(shop), weak = new WeakMap([[shop, {w: 1}]]);
var closure = (() => { const kept = {}; return () => kept })();
var out = document.createElement("section"); out.append(document.createElement("b"));
var here = document.getElementById("a");
var bytes = new Uint8Array(5000), re = /a+/g, bound = closure.bind(shop), get = { get acc() { return 1 } };
</script>`

func (c *talker) heap(params string) *heapFile {
	c.t.Helper()
	n := len(c.said())
	c.must("HeapProfiler.takeHeapSnapshot", params)
	return heapIn(c.t, c.said()[n:])
}

func TestHeapSnapshot(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": heapPage})+"/")
	c := newTalker(t, b)
	c.must("HeapProfiler.enable", "{}")
	h := c.heap("{}")
	follow := func(n int, path ...string) string {
		for _, p := range path {
			to, ok := h.links(n)[p]
			if !ok {
				return fmt.Sprintf("%s has no %q, only %v", h.say(n), p, h.links(n))
			}
			n = to
		}
		return h.say(n)
	}
	for _, x := range []struct {
		global, want string
		path         []string
	}{
		{"shop", "object Shop", nil},
		{"branch", "object Branch", nil},
		{"shop", "string Käse 𝒳", []string{"property name"}},
		{"shop", "number heap number", []string{"property items", "element 0"}},
		{"shop", "string three", []string{"property items", "element 1"}},
		{"shop", "bigint bigint", []string{"property <symbol s>"}},
		{"shop", "object Object", []string{"property #till"}},
		{"map", "object Shop", []string{"internal table", "internal 1"}},
		{"set", "object Shop", []string{"internal table", "internal 0"}},
		{"ref", "object Shop", []string{"weak target"}},
		{"closure", "object Object", []string{"internal context", "context kept"}},
		{"out", "native <section>", nil},
		{"out", "native <b>", []string{"element 1"}},
		{"here", `native <p id="a" title="b">`, nil},
		{"bytes", "native system / JSArrayBufferData", []string{"internal buffer", "internal backing_store"}},
		{"re", "regexp a+", nil},
		{"bound", "closure ", []string{"internal bound_function"}},
		{"get", "closure get acc", []string{"property get acc"}},
	} {
		if got := follow(h.global(t, x.global), x.path...); got != x.want {
			t.Errorf("%s %v: %s, want %s", x.global, x.path, got, x.want)
		}
	}
	if d := h.Nodes[h.global(t, "out")+5]; d != 2 {
		t.Errorf("an element out of the page: %d", d)
	}
	if d := h.Nodes[h.global(t, "here")+5]; d != 1 {
		t.Errorf("an element in the page: %d", d)
	}
	pair := false
	for name := range h.links(h.global(t, "shop")) {
		pair = pair || strings.Contains(name, "part of key (Shop @") && strings.Contains(name, "pair in WeakMap")
	}
	if !pair {
		t.Error("nothing of the weak map's pair")
	}

	// What stays has its number in the next one, and what is new a higher one.
	c.eval("globalThis.later = new Shop, 1")
	was := h
	h = c.heap(`{"reportProgress":true,"captureNumericValue":true}`)
	texts := func(h *heapFile) string { // the page's scripts know none of these
		s := ""
		for i := 0; i < len(h.Nodes); i += 6 {
			if say := h.say(i); say == "native Text" || say == "native SVGPathElement" {
				s += fmt.Sprintln(say, h.id(i))
			}
		}
		return s
	}
	if a, b := texts(was), texts(h); a != b || !strings.Contains(a, "Text") || !strings.Contains(a, "Path") {
		t.Errorf("nodes were\n%sand are\n%s", a, b)
	}
	last := 0
	for i := 0; i < len(was.Nodes); i += 6 {
		last = max(last, was.id(i))
	}
	for _, g := range []string{"shop", "map", "closure", "out", "bytes", "re"} {
		if a, b := was.id(was.global(t, g)), h.id(h.global(t, g)); a != b {
			t.Errorf("%s was %d and is %d", g, a, b)
		}
	}
	if id := h.id(h.global(t, "later")); id <= last {
		t.Errorf("a new object has the id %d, the last was %d", id, last)
	}
	if got := follow(h.global(t, "shop"), "property items", "element 0", "internal value"); got != "string 1.5" {
		t.Errorf("a number's value: %s", got)
	}
	if !slices.ContainsFunc(c.said(), func(s string) bool { return strings.Contains(s, `"finished":true`) }) {
		t.Error("no progress")
	}
	c.must("HeapProfiler.collectGarbage", "{}")
	if got := c.ask("HeapProfiler.stopSampling", "{}"); got != "error: V8 sampling heap profiler was not started." {
		t.Error(got)
	}
	if got := c.ask("HeapProfiler.takeHeapSnapshot", `{"reportProgress":7}`); !strings.HasPrefix(got, "error: ") {
		t.Error(got)
	}
}

func TestHeapTimeline(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": heapPage})+"/")
	c := newTalker(t, b)
	c.must("HeapProfiler.startTrackingHeapObjects", `{"trackAllocations":false}`)
	count := func(what string) (n int) {
		for _, e := range c.said() {
			if strings.Contains(e, what) {
				n++
			}
		}
		return n
	}
	if n := count("HeapProfiler."); n > 0 {
		t.Errorf("%d events before the answer", n)
	}
	wait := func(n int) {
		for start := time.Now(); count("HeapProfiler.lastSeenObjectId") < n && time.Since(start) < 20*time.Second; {
			b.tick()
		}
	}
	wait(1)
	c.eval("globalThis.many = Array.from({length: 1000}, () => new Shop), 1")
	wait(3)
	n := len(c.said())
	c.must("HeapProfiler.stopTrackingHeapObjects", `{"reportProgress":false}`)
	h := heapIn(t, c.said()[n:])
	if len(h.Samples) < 6 || len(h.Samples)%2 != 0 {
		t.Fatalf("samples: %v", h.Samples)
	}
	for i := 2; i < len(h.Samples); i++ {
		if h.Samples[i] < h.Samples[i-2] {
			t.Fatalf("samples: %v", h.Samples)
		}
	}
	if first, id := h.Samples[1], h.id(h.global(t, "many")); id <= first {
		t.Errorf("what is new has the id %d, those before end at %d", id, first)
	}
	if count("HeapProfiler.heapStatsUpdate") < 2 {
		t.Error("no numbers came")
	}
	// It is over.
	n = count("HeapProfiler.lastSeenObjectId")
	for range 5 {
		time.Sleep(20 * time.Millisecond)
		b.tick()
	}
	if count("HeapProfiler.lastSeenObjectId") != n {
		t.Error("it goes on")
	}
}

func TestDOMCounters(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<!DOCTYPE html><p>a</p><script></script>`})+"/")
	c := newTalker(t, b)
	read := func() (n struct{ Documents, Nodes, JSEventListeners int }) {
		if err := json.Unmarshal([]byte(c.ask("Memory.getDOMCounters", "{}")), &n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	a := read()
	c.eval(`document.body.append(document.createElement("i"), "text"), document.body.onclick = () => {}, document.querySelector("p").addEventListener("x", () => {}), 1`)
	z := read()
	if a.Documents < 1 || z.Documents != a.Documents || z.Nodes != a.Nodes+2 || z.JSEventListeners != a.JSEventListeners+2 {
		t.Errorf("%+v, then %+v", a, z)
	}
}

// An object found by the id that a snapshot has for it, and the other way round.
func TestHeapObjects(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<script>class Kept { a = 1 }; var kept = new Kept(), list = [1, 2], f = () => 1</script>`})+"/")
	c := newTalker(t, b)
	for expr, want := range map[string]string{"kept": `"description":"Kept"`, "list": `"description":"Array(2)"`, "f": `"className":"Function"`} {
		var o struct{ Result struct{ ObjectID string } }
		json.Unmarshal([]byte(c.ask("Runtime.evaluate", fmt.Sprintf(`{"expression":%q}`, expr))), &o)
		ask := func() (id string) {
			var in struct{ HeapSnapshotObjectID string }
			got := c.ask("HeapProfiler.getHeapObjectId", fmt.Sprintf(`{"objectId":%q}`, o.Result.ObjectID))
			if json.Unmarshal([]byte(got), &in); in.HeapSnapshotObjectID == "" || in.HeapSnapshotObjectID == "0" {
				t.Fatal(expr, got)
			}
			return in.HeapSnapshotObjectID
		}
		id := ask()
		c.ask("HeapProfiler.takeHeapSnapshot", "{}")
		if again := ask(); again != id {
			t.Errorf("%s: %s is %s after a snapshot", expr, id, again)
		}
		if got := c.ask("HeapProfiler.getObjectByHeapObjectId", fmt.Sprintf(`{"objectId":%q}`, id)); !strings.Contains(got, want) {
			t.Errorf("%s: %s", expr, got)
		}
		c.must("HeapProfiler.addInspectedHeapObject", fmt.Sprintf(`{"heapObjectId":%q}`, id))
		if got := c.ask("Runtime.evaluate", fmt.Sprintf(`{"expression":"$0 === %s","includeCommandLineAPI":true}`, expr)); !strings.Contains(got, `"value":true`) {
			t.Errorf("$0 for %s: %s", expr, got)
		}
	}
	for id, want := range map[string]string{"x": "error: Invalid heap snapshot object id", "-1": "error: Object is not available", "2000000000": "error: Object is not available"} {
		if got := c.ask("HeapProfiler.getObjectByHeapObjectId", fmt.Sprintf(`{"objectId":%q}`, id)); got != want {
			t.Errorf("%s: %s", id, got)
		}
		if got := c.ask("HeapProfiler.addInspectedHeapObject", fmt.Sprintf(`{"heapObjectId":%q}`, id)); got != want {
			t.Errorf("$0 for %s: %s", id, got)
		}
	}
}

// Functions, and objects of classes and generators, say where in the scripts they come
// from. locations.txt has what Chromium 162 says of this page, without the closures of whole scripts, which it still has.
func TestHeapLocations(t *testing.T) {
	src, err := os.ReadFile("testdata/locations.js")
	if err != nil {
		t.Fatal(err)
	}
	b := newTab(t, site(t, map[string]string{"/": "<!DOCTYPE html><title>l</title><script src=loc.js></script><script>  function inPage(a) { return a } held.push(inPage)</script>\n", "/loc.js": string(src)})+"/")
	c := newTalker(t, b)
	c.must("HeapProfiler.enable", "{}")
	h := c.heap("{}")
	var got []string
	for i := 0; i+4 <= len(h.Locations); i += 4 {
		// Chromium has the name of the class there.
		say := strings.Replace(h.say(h.Locations[i]), "<instance_members_initializer>", "Bare", 1)
		got = append(got, fmt.Sprintf("%s %d:%d", say, h.Locations[i+2], h.Locations[i+3]))
	}
	slices.Sort(got)
	want, err := os.ReadFile("testdata/locations.txt")
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Fields(strings.ReplaceAll(string(want), "\r", "")); strings.Join(strings.Fields(strings.Join(got, "\n")), " ") != strings.Join(w, " ") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), want)
	}
}
