package gomiumgio

import (
	"context"
	"io"
	"slices"
	"sync"
	"time"

	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/transfer"
	"gioui.org/layout"
)

// clipReads are scripts that wait for the clipboard, which only the window reads.
type clipReads struct {
	mu      sync.Mutex
	waiting []chan string
	asked   bool // the window has asked for it
}

// clipWait is how long to wait: a clipboard without text sends nothing.
const clipWait = time.Second

// readClipboard is the text on the clipboard. It is called by pages.
func (w *Tab) readClipboard(ctx context.Context) string {
	c, got := &w.clips, make(chan string, 1)
	c.mu.Lock()
	c.waiting = append(c.waiting, got)
	c.mu.Unlock()
	w.poke()
	ctx, cancel := context.WithTimeout(ctx, clipWait)
	defer cancel()
	select {
	case s := <-got:
		return s
	case <-ctx.Done():
	case <-w.ctx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waiting = slices.DeleteFunc(c.waiting, func(o chan string) bool { return o == got })
	c.asked = c.asked && len(c.waiting) > 0
	return ""
}

// serveClipboard reads it for those who wait.
func (w *Tab) serveClipboard(gtx layout.Context) {
	c := &w.clips
	event.Op(gtx.Ops, c)
	for {
		ev, ok := gtx.Event(transfer.TargetFilter{Target: c, Type: "application/text"})
		if !ok {
			break
		}
		e, ok := ev.(transfer.DataEvent)
		if !ok {
			continue
		}
		var b []byte
		if r := e.Open(); r != nil {
			b, _ = io.ReadAll(io.LimitReader(r, 4<<20))
			r.Close()
		}
		c.mu.Lock()
		for _, to := range c.waiting {
			to <- string(b)
		}
		c.waiting, c.asked = nil, false
		c.mu.Unlock()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.waiting) > 0 && !c.asked {
		c.asked = true
		gtx.Execute(clipboard.ReadCmd{Tag: c})
	}
}
