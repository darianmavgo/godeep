package gomiumgio

import (
	"context"
	"sync/atomic"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// A page is shown as soon as it is styled, and lives from then on: it moves,
// scrolls and takes clicks and keys while its scripts are still to come. Its load
// goes on meanwhile, on the goroutine of the load, which does nothing to the page
// itself but hands that to the window as turns.

// turn is something the load of a page does to it.
type turn struct {
	page  *content.Page
	do    func()
	begun atomic.Bool // or given up
	done  chan bool   // whether it was done
}

// onLive returns the content.Options.OnLive of the load seq, whose target is
// what the address bar shows. "": the page's own address.
func (w *Tab) onLive(ctx context.Context, seq int, target string, push bool) func(*content.Page) func(func()) bool {
	return func(p *content.Page) func(func()) bool {
		select {
		case w.pages <- loaded{seq: seq, target: target, webPage: p, live: true, pushedHistory: push}:
			w.poke()
		case <-ctx.Done():
			return nil // the window has not got it
		}
		return w.turnsOf(ctx, p)
	}
}

// turnsOf returns what does something to p for its load, when the window gives it to it.
func (w *Tab) turnsOf(ctx context.Context, p *content.Page) func(func()) bool {
	return func(do func()) bool {
		t := &turn{page: p, do: do, done: make(chan bool, 1)}
		select {
		case w.turns <- t:
			w.poke()
		case <-ctx.Done():
			return false
		}
		select {
		case ok := <-t.done:
			return ok
		case <-ctx.Done():
			if !t.begun.Swap(true) {
				return false
			}
			return <-t.done // do has the page yet
		}
	}
}

// takeTurns gives the page to its load, if that waits for it. It goes on with its
// own tasks right after.
func (w *Tab) takeTurns() {
	ws := &w.web
	for w.takeBack(0) {
		select {
		case t := <-w.turns:
			if t.begun.Swap(true) {
				continue
			}
			if t.page != ws.page {
				t.done <- false
				continue
			}
			behind := w.behind.Load()
			w.runAway(ws.viewW, func(p *content.Page, focused *dom.Node) (tickResult, *dom.Node) {
				var r tickResult
				p.SetHidden(behind)
				t.do()
				t.done <- true
				if !behind {
					p.ShowMotion()
				}
				r.dirty, r.wait, r.wantsFrame = p.Tick()
				r.dirty = p.ConsumeDOMChanged() || r.dirty
				return r, focused
			}, nil)
			if behind || !ws.cacheValid { // no frame waits for it
				ws.away.miss()
			}
		default:
			return
		}
	}
}
