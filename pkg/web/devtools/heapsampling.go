package devtools

import (
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8"
)

// "Allocation sampling" of the Memory panel (V8HeapProfilerAgentImpl::startSampling);
// v8.Allocations says how it comes to its numbers.

type samplingNode struct {
	Call     callFrame       `json:"callFrame"`
	Self     uint64          `json:"selfSize"`
	ID       int             `json:"id"`
	Children []*samplingNode `json:"children"`
}

type samplingSample struct {
	Size    uint64 `json:"size"`
	Node    int    `json:"nodeId"`
	Ordinal int    `json:"ordinal"`
}

func (h *heapProfiler) sample(c *Call) (any, error) {
	in := struct {
		Interval float64 `json:"samplingInterval"`
		Depth    float64 `json:"stackDepth"`
	}{1 << 15, 128}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	switch {
	case in.Interval < 1:
		return nil, &Error{Code: serverError, Message: "Invalid sampling interval"}
	case in.Depth < 1:
		return nil, &Error{Code: serverError, Message: "Invalid stack depth"}
	case h.made != nil:
		return nil, nil
	}
	h.made = v8.NewAllocations(nil, uint64(min(in.Interval, 1<<40)), int(min(in.Depth, 1<<20)))
	js.Sampled(h.made, h.runtime())
	return nil, nil
}

func (h *heapProfiler) runtime() *js.Runtime {
	if h.s.page == nil {
		return nil
	}
	return h.s.page.Runtime
}

func (h *heapProfiler) unsample() {
	if h.made != nil {
		js.Sampled(h.made, nil)
		h.made = nil
	}
}

func (h *heapProfiler) sampled(*Call) (any, error) {
	if h.made == nil {
		return nil, &Error{Code: serverError, Message: "V8 sampling heap profiler was not started."}
	}
	tree, seen := h.made.Seen()
	self := make([]uint64, len(tree)+1)
	samples := make([]samplingSample, 0, len(seen))
	for i, s := range seen {
		self[s.Node] += s.Bytes
		samples = append(samples, samplingSample{s.Bytes, s.Node, i + 1})
	}
	head := h.samplingTree(tree, self, 1)
	return map[string]any{"profile": map[string]any{"head": head, "samples": samples}}, nil
}

// samplingTree is the node with that id and those below it. A stack has 255 functions at
// most, so it isn't deep.
func (h *heapProfiler) samplingTree(tree []v8.ProfileNode, self []uint64, id int) *samplingNode {
	n := &tree[id-1]
	out := &samplingNode{Call: frameOf(n, h.runtime()), Self: self[id], ID: id, Children: []*samplingNode{}}
	for _, k := range n.Children {
		if tree[k-1].Script != nil { // not (program) and (idle)
			out.Children = append(out.Children, h.samplingTree(tree, self, k))
		}
	}
	return out
}
