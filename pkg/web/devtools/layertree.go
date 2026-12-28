package devtools

import (
	"encoding/json"
	"reflect"
	"strconv"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/paint"
)

// LayerTree: the Layers panel (blink's inspector_layer_tree_agent.cc). Gomium paints a page
// at once, so the layers are those that Chromium would make of it (paint.Layers).

func init() { Register("LayerTree", newLayerTree) }

type layerTree struct {
	s      *Session
	on     bool
	turn   int // of the watching: that of an older one ends
	seen   int
	ids    map[layerKey]string
	last   int
	byID   map[string]*paint.Layer
	times  map[string]int // how often each was painted
	drawn  map[string][]paint.Step
	told   []fields
	shots  map[string]*paint.Picture
	number int
}

type layerKey struct {
	node *dom.Node
	key  string
	n    int // of those that are alike
}

func newLayerTree(s *Session) Part {
	l := &layerTree{s: s, shots: map[string]*paint.Picture{}}
	l.forget()
	return Part{
		Commands: Commands{
			"enable":             func(*Call) (any, error) { l.enable(); return nil, nil },
			"disable":            func(*Call) (any, error) { l.disable(); return nil, nil },
			"compositingReasons": l.reasons,
			"makeSnapshot":       l.makeSnapshot,
			"loadSnapshot":       l.loadSnapshot,
			"releaseSnapshot":    l.releaseSnapshot,
			"replaySnapshot":     l.replaySnapshot,
			"profileSnapshot":    l.profileSnapshot,
			"snapshotCommandLog": l.commandLog,
		},
		Page: func(*content.Page) {
			l.forget()
			if l.on {
				l.watch()
			}
		},
		Close: l.disable,
	}
}

func (l *layerTree) forget() {
	l.ids, l.byID, l.times, l.drawn, l.told = map[layerKey]string{}, map[string]*paint.Layer{}, map[string]int{}, map[string][]paint.Step{}, nil
	l.seen = -1
}

func (l *layerTree) enable() {
	if l.on {
		return
	}
	l.on = true
	l.watch()
}

func (l *layerTree) disable() {
	l.on = false
	l.turn++
	clear(l.shots)
}

// watch looks whether the page looks different, ten times a second at most.
func (l *layerTree) watch() {
	l.turn++
	turn, page := l.turn, l.s.page
	if page == nil {
		return
	}
	var look func()
	look = func() {
		if !l.on || l.turn != turn || l.s.page != page || l.s.over {
			return
		}
		wait := 100 * time.Millisecond
		l.s.guard("LayerTree", func() {
			if at := page.LookedAt(); at != l.seen {
				start := time.Now()
				l.tell()
				l.seen = page.LookedAt()
				wait = max(wait, 10*time.Since(start))
			}
		})
		if page.Runtime != nil {
			page.Runtime.After(wait, look)
		}
	}
	if page.Runtime == nil && page.EnsureJS() != nil {
		return
	}
	page.Runtime.After(0, look)
}

func (l *layerTree) id(k layerKey) string {
	if l.ids[k] == "" {
		l.last++
		l.ids[k] = strconv.Itoa(l.last)
	}
	return l.ids[k]
}

// tell sends the layers if they aren't what the client was told of.
func (l *layerTree) tell() {
	page := l.s.page
	if page.Doc == nil {
		return
	}
	w, h, _, _ := page.Viewport()
	bw, bh := page.WindowBars()
	root := l.id(layerKey{key: "root"})
	all := []fields{{"layerId": root, "offsetX": 0, "offsetY": 0, "width": 0, "height": 0, "paintCount": 0, "drawsContent": true}}
	clear(l.byID)
	l.byID[root] = nil
	alike := map[layerKey]int{}
	for _, y := range page.Layers() {
		k := layerKey{node: y.Node, key: y.Key}
		alike[k]++
		k.n = alike[k]
		id := l.id(k)
		l.byID[id] = y
		if y.Pictured && !y.Plain {
			steps := y.Picture().Log()
			if was, ok := l.drawn[id]; !ok || !reflect.DeepEqual(was, steps) {
				l.drawn[id] = steps
				l.times[id]++
			}
		}
		f := fields{"layerId": id, "parentLayerId": root, "offsetX": 0, "offsetY": 0, "width": y.W, "height": y.H, "paintCount": l.times[id], "drawsContent": y.Draws}
		if y.Node != nil {
			f["backendNodeId"] = l.s.Nodes().Backend(y.Node)
		}
		if y.Transformed {
			f["transform"], f["anchorX"], f["anchorY"], f["anchorZ"] = paint.Columns(y.Screen), 0, 0, 0
		}
		var rects []any
		for _, r := range y.Wheel {
			at := fields{"x": r[0], "y": r[1], "width": r[2], "height": r[3]}
			rects = append(rects, fields{"rect": at, "type": "RepaintsOnScroll"})
		}
		for _, r := range y.Touch {
			at := fields{"x": r[0], "y": r[1], "width": r[2], "height": r[3]}
			rects = append(rects, fields{"rect": at, "type": "TouchEventHandler"})
		}
		if rects != nil {
			f["scrollRects"] = rects
		}
		if t := y.Stick; t != nil {
			rect := func(r [4]float64) fields { return fields{"x": r[0], "y": r[1], "width": r[2], "height": r[3]} }
			f["stickyPositionConstraint"] = fields{"stickyBoxRect": rect(t.Box), "containingBlockRect": rect(t.Holder)}
		}
		all = append(all, f)
	}
	view := l.id(layerKey{key: "viewport"})
	l.byID[view] = &paint.Layer{W: w - bw, H: h - bh, Why: paint.WhyViewport}
	all = append(all, fields{"layerId": view, "parentLayerId": root, "offsetX": 0, "offsetY": 0, "width": w - bw, "height": h - bh, "paintCount": 0, "drawsContent": false})
	if !reflect.DeepEqual(all, l.told) {
		l.told = all
		l.s.Event("LayerTree.layerTreeDidChange", fields{"layers": all})
	}
}

func layerError(text string) error { return &Error{Code: serverError, Message: text} }

func (l *layerTree) layer(id string) (*paint.Layer, error) {
	if _, err := strconv.Atoi(id); err != nil {
		return nil, layerError("Invalid layer id")
	}
	y, ok := l.byID[id]
	if !ok {
		return nil, layerError("No layer matching given id found")
	}
	return y, nil
}

func (l *layerTree) reasons(c *Call) (any, error) {
	var in struct{ LayerID string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	y, err := l.layer(in.LayerID)
	if err != nil {
		return nil, err
	}
	var why paint.Reasons
	if y != nil {
		why = y.Why
	}
	ids, text := why.Names()
	return fields{"compositingReasons": text, "compositingReasonIds": ids}, nil
}

func (l *layerTree) makeSnapshot(c *Call) (any, error) {
	var in struct{ LayerID string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	y, err := l.layer(in.LayerID)
	switch {
	case err != nil:
		return nil, err
	case y == nil || !y.Draws:
		return nil, layerError("Layer does not draw content")
	case !y.Pictured:
		return nil, layerError("Layer does not produce picture")
	}
	return l.keep(y.Picture()), nil
}

func (l *layerTree) keep(p *paint.Picture) any {
	l.number++
	id := strconv.Itoa(l.number)
	l.shots[id] = p
	return fields{"snapshotId": id}
}

func (l *layerTree) loadSnapshot(c *Call) (any, error) {
	var in struct {
		Tiles []struct {
			X, Y    float64
			Picture string
		}
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if len(in.Tiles) == 0 {
		return nil, layerError("Invalid argument, no tiles provided")
	}
	return nil, layerError("Invalid snapshot format") // they are Skia's own, which only a recording of Chromium has
}

func (l *layerTree) shot(id string) (*paint.Picture, error) {
	if p := l.shots[id]; p != nil {
		return p, nil
	}
	return nil, layerError("Snapshot not found")
}

func (l *layerTree) releaseSnapshot(c *Call) (any, error) {
	var in struct{ SnapshotID string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if _, err := l.shot(in.SnapshotID); err != nil {
		return nil, err
	}
	delete(l.shots, in.SnapshotID)
	return nil, nil
}

func (l *layerTree) replaySnapshot(c *Call) (any, error) {
	in := struct {
		SnapshotID       string
		FromStep, ToStep int
		Scale            *float64
	}{}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p, err := l.shot(in.SnapshotID)
	if err != nil {
		return nil, err
	}
	if in.FromStep < 0 || in.ToStep < 0 {
		return nil, layerError("Invalid argument, fromStep and toStep must be non-negative")
	}
	scale := 1.0
	if in.Scale != nil {
		scale = *in.Scale
	}
	if !(scale > 0) || scale > 1e6 {
		return nil, layerError("Invalid argument, scale must be positive and finite")
	}
	png, ok := p.PNG(in.FromStep, in.ToStep, scale)
	if !ok {
		return nil, layerError("Image encoding failed")
	}
	return fields{"dataURL": "data:image/png;base64," + png}, nil
}

func (l *layerTree) profileSnapshot(c *Call) (any, error) {
	in := struct {
		SnapshotID     string
		MinRepeatCount *int
		MinDuration    float64
		ClipRect       *struct{ X, Y, Width, Height float64 }
	}{}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p, err := l.shot(in.SnapshotID)
	if err != nil {
		return nil, err
	}
	times := 1
	if in.MinRepeatCount != nil {
		times = *in.MinRepeatCount
	}
	if times <= 0 {
		return nil, layerError("Invalid argument, minRepeatCount must be positive")
	}
	if !(in.MinDuration >= 0) || in.MinDuration > 1e9 {
		return nil, layerError("Invalid argument, minDuration must be non-negative and finite")
	}
	return fields{"timings": p.Profile(times, time.Duration(in.MinDuration*float64(time.Second)))}, nil
}

func (l *layerTree) commandLog(c *Call) (any, error) {
	var in struct{ SnapshotID string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p, err := l.shot(in.SnapshotID)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(p.Log())
	return fields{"commandLog": json.RawMessage(b)}, err
}
