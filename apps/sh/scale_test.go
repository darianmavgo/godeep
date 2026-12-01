package sh

import (
	"context"
	"encoding/json"
	"image"
	"strings"
	"sync"
	"testing"

	"godeep/kernel/gpu"
	"godeep/kernel/ipc"
)

// growDisplay is a memDisplay whose size changes (gpu.Resizer), as
// Parallels' virtio-gpu: GOP's 1024x768 first, then the Retina window.
type growDisplay struct {
	memDisplay
	mu       sync.Mutex
	size     image.Point
	watchers []chan image.Point
}

func (d *growDisplay) Size() image.Point { d.mu.Lock(); defer d.mu.Unlock(); return d.size }
func (d *growDisplay) Watch(ctx context.Context) <-chan image.Point {
	c := make(chan image.Point, 1)
	d.mu.Lock()
	d.watchers = append(d.watchers, c)
	d.mu.Unlock()
	return c
}
func (d *growDisplay) resize(p image.Point) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.size = p
	for _, c := range d.watchers {
		select {
		case <-c:
		default:
		}
		c <- p
	}
}

var _ gpu.Resizer = (*growDisplay)(nil)

func TestScaleFor(t *testing.T) {
	for _, c := range []struct {
		w, want int
	}{{1024, 1}, {1600, 1}, {1728, 1}, {2284, 2}, {3024, 2}, {3456, 2}, {5120, 3}} {
		if got := scaleFor(image.Pt(c.w, 1000)); got != c.want {
			t.Errorf("scaleFor(%d) = %d, want %d", c.w, got, c.want)
		}
	}
}

func TestDesktopFollowsDisplayScale(t *testing.T) {
	s := newShell(t)
	d := &growDisplay{size: image.Pt(1024, 768)}
	got := make(chan *desktop, 1)
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runDesktop(ctx, s.env, s.sh, d, nil, 1, func(dk *desktop) { got <- dk }) }()
	<-got
	state := func() (LookState, bool) {
		port, err := ipc.Lookup[LookReq, []byte](s.env.Ports, LookPort)
		if err != nil {
			return LookState{}, false
		}
		b, err := port.Call(ctx, LookReq{Op: "state"})
		if err != nil {
			return LookState{}, false
		}
		var st LookState
		return st, json.Unmarshal(b, &st) == nil
	}
	var small LookTerm
	waitUntil(t, "a terminal at scale 1", func() bool {
		st, ok := state()
		if !ok || len(st.Terminals) != 1 || !strings.Contains(strings.Join(st.Terminals[0].Lines, "\n"), "godeep$") {
			return false
		}
		small = st.Terminals[0]
		return true
	})
	d.resize(image.Pt(3456, 2168))
	waitUntil(t, "terminal re-laid out at scale 2", func() bool {
		st, ok := state()
		if !ok || len(st.Terminals) != 1 || st.Size != image.Pt(3456, 2168) {
			return false
		}
		lt := st.Terminals[0]
		c := st.Windows[lt.Window].Content
		grid := image.Rect(lt.Origin.X, lt.Origin.Y, lt.Origin.X+lt.Cols*lt.CellW, lt.Origin.Y+lt.Rows*lt.CellH)
		return lt.CellH >= 2*small.CellH-1 && lt.CellW >= 2*small.CellW-1 && grid.In(c) &&
			strings.Contains(strings.Join(lt.Lines, "\n"), "godeep$") && st.Bar.Dy() == 2*28
	})
	cancel()
	<-done
}
