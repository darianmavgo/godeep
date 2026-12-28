package devtools

import (
	"encoding/json"
	"strings"
	"testing"
)

const samplingPage = `<!DOCTYPE html><script>
function testMain() { makeDeepCallStack(10, junkGenerator); makeDeepCallStack(2, count) }
function makeDeepCallStack(depth, action) { if (depth) makeDeepCallStack(depth - 1, action); else action() }
function junkGenerator() {
  const junk = new Array(3000); window.junk = junk;
  for (let i = 1; i < junk.length; ++i) junk[i] = new Array(i).fill(i);
}
function count() { let n = 0; for (let i = 0; i < 300000; i++) n += i & 3; return n }
</script>`

func TestAllocationSampling(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": samplingPage, "/next": samplingPage})+"/")
	c := newTalker(t, b)
	const off = "error: V8 sampling heap profiler was not started."
	for cmd, want := range map[string]string{
		`stopSampling {}`:                        off,
		`getSamplingProfile {}`:                  off,
		`startSampling {"samplingInterval":0}`:   "error: Invalid sampling interval",
		`startSampling {"stackDepth":0.5}`:       "error: Invalid stack depth",
		`startSampling {"stackDepth":1e300}`:     "{}",
		`startSampling {"samplingInterval":512}`: "{}", // it goes on
	} {
		name, params, _ := strings.Cut(cmd, " ")
		if got := c.ask("HeapProfiler."+name, params); got != want {
			t.Errorf("%s: %s, want %s", cmd, got, want)
		}
		c.must("HeapProfiler.disable", "{}")
	}

	c.must("HeapProfiler.startSampling", `{"samplingInterval":16384}`)
	b.Navigate(b.page.URL + "next")
	b.show() // it goes on in the next page
	c.eval("testMain()")
	type node struct {
		CallFrame struct {
			FunctionName, URL string
			LineNumber        int
		}
		SelfSize, ID int
		Children     []*node
	}
	var got struct {
		Profile struct {
			Head    *node
			Samples []struct{ Size, NodeID, Ordinal int }
		}
	}
	if err := json.Unmarshal([]byte(c.ask("HeapProfiler.getSamplingProfile", "{}")), &got); err != nil {
		t.Fatal(err)
	}
	sizes, lines, all, depth := map[string]int{}, map[string]int{}, 0, 0
	var walk func(n *node, d int)
	walk = func(n *node, d int) {
		f := n.CallFrame
		sizes[f.FunctionName] += n.SelfSize
		lines[f.FunctionName] = f.LineNumber
		all += n.SelfSize
		if f.FunctionName == "junkGenerator" {
			depth = d
		}
		for _, k := range n.Children {
			walk(k, d+1)
		}
	}
	walk(got.Profile.Head, 0)
	if n := sizes["junkGenerator"]; n < 10e6 || n < all*8/10 { // 4.5 million elements
		t.Errorf("junkGenerator has %d bytes of %v", n, sizes)
	}
	if n := sizes["count"]; n > all/10 {
		t.Errorf("a function that makes nothing has %d of %d bytes", n, all)
	}
	if lines["junkGenerator"] != 3 || depth < 12 {
		t.Errorf("junkGenerator is on line %d, %d below the root", lines["junkGenerator"], depth)
	}
	sum := 0
	for i, s := range got.Profile.Samples {
		sum += s.Size
		if s.Ordinal != i+1 || s.NodeID == 0 {
			t.Errorf("sample %d: %+v", i, s)
		}
	}
	if sum != all {
		t.Errorf("the samples have %d bytes, the nodes %d", sum, all)
	}
	if got := c.ask("HeapProfiler.stopSampling", "{}"); !strings.HasPrefix(got, `{"profile":`) {
		t.Error(got)
	}
	if got := c.ask("HeapProfiler.stopSampling", "{}"); got != off {
		t.Error(got)
	}
}
