// SPDX-License-Identifier: Unlicense OR MIT

package input

import (
	"image"
	"runtime"
	"testing"
	"weak"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/op/clip"
)

// A tag that is no longer in a frame isn't kept, however many there were in the frames
// before.
func TestTagsForgotten(t *testing.T) {
	type content struct{ page [1 << 10]*int }
	var r Router
	var ops op.Ops
	stay := new(content)
	frame := func(tags ...*content) {
		ops.Reset()
		var all []event.Filter
		for _, tag := range tags {
			for _, name := range []key.Name{"A", "B", "C", "D"} {
				all = append(all, key.Filter{Focus: tag, Name: name})
			}
			all = append(all, key.FocusFilter{Target: tag}, pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Move | pointer.Enter})
			area := clip.Rect(image.Rect(0, 0, 100, 100)).Push(&ops)
			event.Op(&ops, tag)
			area.Pop()
		}
		for {
			if _, ok := r.Event(all...); !ok {
				break
			}
		}
		r.Frame(&ops)
	}
	var gone []weak.Pointer[content]
	func() {
		tags := []*content{stay}
		for range 5 {
			c := new(content)
			tags, gone = append(tags, c), append(gone, weak.Make(c))
		}
		for range 3 {
			frame(tags...)
			r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(50, 50)})
			r.Source().Execute(key.FocusCmd{Tag: tags[5]})
			r.Queue(key.Event{Name: "A", State: key.Press})
		}
	}()
	for range 4 {
		frame(stay)
		r.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(60, 60)})
	}
	runtime.GC()
	runtime.GC()
	for i, c := range gone {
		if c.Value() != nil {
			t.Errorf("tag %d is still in memory", i)
		}
	}
	runtime.KeepAlive(&r)
	runtime.KeepAlive(stay)
}
