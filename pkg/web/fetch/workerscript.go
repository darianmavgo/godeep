package fetch

import (
	"context"
	"sync"
)

// WorkerScript is the loading of a worker's script for the developer tools. Whoever asks
// for it is told of the request, and that the answer is Handed; the answer itself belongs
// to the worker, which is there only once the script is (NetworkHandler's
// RecordWorkerMainScriptResponse, WorkerMainScriptLoader).
type WorkerScript struct {
	Apart bool // of a service worker, to which the request belongs too

	mu    sync.Mutex
	from  *Watch
	sent  *Sent
	last  *Answered
	came  int
	ended *Ended
	seen  bool // the asking side has the Network of the tools
}

// ScriptOf is the first step that a worker is told: its script is being loaded with Sent.
type ScriptOf struct {
	*Sent
	Asked bool // another session was told of the request
}

// ScriptBack says that the Handed answer to the request ID is that of its asker after all:
// no worker comes of it.
type ScriptBack struct{ ID string }

type scriptKey struct{}

// WithWorkerScript has the next request with ctx be that for the script s.
func WithWorkerScript(ctx context.Context, s *WorkerScript) context.Context {
	if s == nil {
		return ctx
	}
	if s.Apart {
		ctx = WithWatch(ctx, new(Watch))
	}
	return context.WithValue(ctx, scriptKey{}, s)
}

// tell tells of step, or keeps it for the worker that t gets the script of.
func (t *watched) tell(step any) {
	s := t.script
	if s == nil {
		t.w.tell(step)
		return
	}
	s.mu.Lock()
	s.from = t.w
	switch a := step.(type) {
	case *Sent:
		if a.ID == t.id {
			s.sent, s.last, s.came, s.seen = a, nil, 0, t.w.networks.Load() > 0
		}
	case *Answered:
		if a.ID == t.id && !a.Ahead {
			s.last = a
			b := *a
			b.Handed = true
			step = &b
		}
	case *Came:
		if a.ID == t.id {
			s.came += a.Bytes
			b := *a
			b.Handed = true
			step = &b
		}
	case *Ended:
		if a.ID == t.id {
			s.ended = a
			if a.Err == nil {
				b := *a
				b.Handed = true
				step = &b
			}
		}
	}
	s.mu.Unlock()
	t.w.tell(step)
}

// To tells the worker named id, whose requests are told to w, of the answer. The request
// for a service worker goes by that name.
func (s *WorkerScript) To(w *Watch, id string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	sent, a, e, came, seen := s.sent, s.last, s.ended, s.came, s.seen
	s.sent, s.last, s.ended = nil, nil, nil
	s.mu.Unlock()
	if sent == nil || a == nil || e == nil || e.Err != nil {
		return
	}
	if s.Apart {
		b := *sent
		b.ID = id
		sent = &b
		w.tell(sent)
	}
	w.tell(&ScriptOf{sent, seen})
	b := *a
	b.ID = sent.ID
	if b.Timing = nil; a.Timing != nil { // the renderer hears where it came from, but not when
		b.Timing = &Timing{Remote: a.Timing.Remote}
	}
	w.tell(&b)
	if came > 0 {
		w.tell(&Came{ID: sent.ID, Bytes: came, Body: e.Body, At: a.At})
	}
	end := *e
	end.ID = sent.ID
	end.Own = &Sizes{All: max(0, a.Encoded)}
	if e.Own != nil {
		end.Own = &Sizes{All: a.Encoded, Body: e.Own.Body}
	} else if !s.Apart {
		end.Own.Body = max(0, e.WireBytes-end.Own.All)
	}
	w.tell(&end)
}

// Back leaves the answer to who asked for the script.
func (s *WorkerScript) Back() {
	if s == nil {
		return
	}
	s.mu.Lock()
	sent, w := s.sent, s.from
	s.sent = nil
	s.mu.Unlock()
	if sent != nil {
		w.tell(&ScriptBack{sent.ID})
	}
}
