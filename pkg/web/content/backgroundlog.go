package content

import (
	"context"
	"slices"
	"sync"
	"time"

	"godeep/pkg/settings"
)

// What the developer tools record of what service workers do in the background, while they
// are asked to (content/browser/devtools/devtools_background_services_context_impl.cc). It
// is kept with the profile, as is what is being recorded.

// recordsFor is how long a service is recorded unless someone ends it before.
const recordsFor = 3 * 24 * time.Hour

// BackgroundEvent is something recorded.
type BackgroundEvent struct {
	Time         time.Time   `json:"time"`
	Key          string      `json:"key"` // of the site, as StorageKey
	Registration int         `json:"registration"`
	Service      string      `json:"service"` // as in the protocol: pushMessaging
	Name         string      `json:"name"`
	Instance     string      `json:"instance,omitempty"`
	Metadata     [][2]string `json:"metadata,omitempty"` // by name
}

type backgroundLog struct {
	mu     sync.Mutex
	store  *settings.Store
	ctx    context.Context // for the store
	loaded bool
	kept   backgroundKept
	watch  []*backgroundWatcher
}

type backgroundKept struct {
	Until  map[string]time.Time `json:"until"` // the services being recorded
	Events []BackgroundEvent    `json:"events"`
}

type backgroundWatcher struct {
	service string
	state   func(recording bool)
	event   func(BackgroundEvent)
}

const backgroundKey = "background services"

func backgroundIn(st *settings.Store) settings.Table[backgroundKept] {
	return settings.ForPackage[backgroundKept](st, "godeep/pkg/web/content")
}

// backgroundLog is that of p's profile, locked.
func (p *Page) backgroundLog() *backgroundLog {
	l := &p.swHub().background
	l.mu.Lock()
	l.load(p.store, context.WithoutCancel(p.ctxOrBG()))
	return l
}

// load is called with mu held.
func (l *backgroundLog) load(st *settings.Store, ctx context.Context) {
	if !l.loaded {
		l.loaded = true
		if l.store, l.ctx = st, ctx; st != nil {
			l.kept, _, _ = backgroundIn(l.store).Get(l.ctx, backgroundKey)
		}
		if l.kept.Until == nil {
			l.kept.Until = map[string]time.Time{}
		}
		for s, t := range l.kept.Until {
			if t.Before(time.Now()) {
				delete(l.kept.Until, s)
			}
		}
	}
}

// save is called with mu held.
func (l *backgroundLog) save() {
	if l.store != nil {
		_ = backgroundIn(l.store).Put(l.ctx, backgroundKey, l.kept)
	}
}

// record is RecordBackground with mu held.
func (l *backgroundLog) record(service string, on bool) {
	if delete(l.kept.Until, service); on {
		l.kept.Until[service] = time.Now().Add(recordsFor)
	}
	l.save()
	for _, w := range l.watch {
		if w.service == service {
			w.state(on)
		}
	}
}

// RecordBackground starts or ends the recording of a service in p's profile.
func (p *Page) RecordBackground(service string, on bool) {
	l := p.backgroundLog()
	defer l.mu.Unlock()
	l.record(service, on)
}

// ClearBackground forgets what has been recorded of a service.
func (p *Page) ClearBackground(service string) {
	l := p.backgroundLog()
	defer l.mu.Unlock()
	l.kept.Events = slices.DeleteFunc(l.kept.Events, func(e BackgroundEvent) bool { return e.Service == service })
	l.save()
}

// WatchBackground tells whether a service is recorded and what has been, and from then on
// what is new, until stop is called. The functions may be called on any goroutine and must
// return at once.
func (p *Page) WatchBackground(service string, state func(recording bool), event func(BackgroundEvent)) (stop func()) {
	l := p.backgroundLog()
	defer l.mu.Unlock()
	_, on := l.kept.Until[service]
	state(on)
	for _, e := range l.kept.Events {
		if e.Service == service {
			event(e)
		}
	}
	w := &backgroundWatcher{service, state, event}
	l.watch = append(l.watch, w)
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.watch = slices.DeleteFunc(l.watch, func(o *backgroundWatcher) bool { return o == w })
	}
}

// logBackground records e, if its service is recorded.
func (p *Page) logBackground(e BackgroundEvent) {
	l := p.backgroundLog()
	defer l.mu.Unlock()
	until, on := l.kept.Until[e.Service]
	if !on {
		return
	}
	if until.Before(time.Now()) {
		l.record(e.Service, false)
		return
	}
	e.Time = time.Now()
	l.kept.Events = append(l.kept.Events, e)
	l.save()
	for _, w := range l.watch {
		if w.service == e.Service {
			w.event(e)
		}
	}
}

// forgetBackground forgets what a registration has done, which is gone.
func (h *swHub) forgetBackground(reg *swReg) {
	h.mu.Lock()
	st, ctx, id := h.store, h.ctx, reg.num-1
	h.mu.Unlock()
	l := &h.background
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load(st, ctx)
	n := len(l.kept.Events)
	l.kept.Events = slices.DeleteFunc(l.kept.Events, func(e BackgroundEvent) bool { return e.Registration == id })
	if len(l.kept.Events) != n {
		l.save()
	}
}
