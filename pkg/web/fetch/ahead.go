package fetch

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Ahead has pages that were asked for before somebody goes to them, by a name
// for each: its address, or another text that is the same for what is the same
// page.
type Ahead struct {
	mu     sync.Mutex
	by     map[string]*early
	failed time.Time
}

type early struct {
	begun time.Time
	AheadOptions
	head, done chan struct{} // closed when a good answer has begun, and when all has ended
	res        *Response
	err        error
}

// AheadOptions say how a page that was asked for ahead can be used.
type AheadOptions struct {
	Keep time.Duration // for so long
	// Waits: somebody who wants the page before its answer has begun waits for
	// that, for no longer than Wait if that isn't 0.
	Waits  bool
	Wait   time.Duration
	Within time.Duration // all of it has to come in this time, if that isn't 0
	Limit  int           // a longer page isn't kept
	// Use, if set, is asked before the answer is given to somebody.
	Use func(*Response) bool
	// Ended, if set, is told how it went, with what Do gave, and Used that somebody got it.
	// They are called on any goroutine.
	Ended func(*Response, error)
	Used  func()
}

// Start asks for r on a goroutine of spawn, unless name is there already. Of ctx
// only its values matter.
func (a *Ahead) Start(ctx context.Context, f *Fetcher, spawn func(func()), name string, r Request, opt AheadOptions) bool {
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tidy(now)
	if a.by[name] != nil {
		return false
	}
	e := &early{begun: now, AheadOptions: opt, head: make(chan struct{}), done: make(chan struct{})}
	if a.by == nil {
		a.by = map[string]*early{}
	}
	a.by[name] = e
	good := func(code int) bool { return code >= 200 && code < 300 }
	most := f.MaxBody()
	if opt.Limit > 0 {
		most = min(most, opt.Limit)
	}
	begun := false
	var body []byte
	r.OnHead = func(res *Response) {
		if begun = good(res.StatusCode); begun {
			close(e.head)
		}
	}
	r.OnBody = func(b []byte) error {
		if len(body)+len(b) > most {
			return ErrTooLong
		}
		body = append(body, b...)
		return nil
	}
	spawn(func() {
		ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), cmp.Or(opt.Within, opt.Keep))
		defer stop()
		defer close(e.done)
		e.res, e.err = f.Do(ctx, r)
		if e.Ended != nil {
			defer func(res *Response, err error) { e.Ended(res, err) }(e.res, e.err)
		}
		if e.err == nil && !good(e.res.StatusCode) {
			e.err = fmt.Errorf("fetch: the server answered %d", e.res.StatusCode)
		}
		if e.err != nil {
			a.mu.Lock()
			a.failed = time.Now()
			if a.by[name] == e {
				delete(a.by, name)
			}
			a.mu.Unlock()
			return
		}
		if begun {
			e.res.Body = body
		} else { // from the cache
			close(e.head)
		}
	})
	return true
}

func (a *Ahead) tidy(now time.Time) {
	for k, e := range a.by {
		if now.Sub(e.begun) >= e.Keep {
			delete(a.by, k)
		}
	}
}

// Count is how many pages there are, and Failed when one last didn't come.
func (a *Ahead) Count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tidy(time.Now())
	return len(a.by)
}

func (a *Ahead) Failed() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.failed
}

// Has reports whether there is a page with that name, or one is on its way.
func (a *Ahead) Has(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tidy(time.Now())
	return a.by[name] != nil
}

// Drop forgets the page with that name, and Clear all.
func (a *Ahead) Drop(name string) {
	a.mu.Lock()
	delete(a.by, name)
	a.mu.Unlock()
}

func (a *Ahead) Clear() {
	a.mu.Lock()
	a.by = nil
	a.mu.Unlock()
}

// Take is for Request.Ahead: it gives the page with that name, once.
func (a *Ahead) Take(name string) func(context.Context) (*Response, error) {
	if a == nil || name == "" {
		return nil
	}
	var once sync.Once
	return func(ctx context.Context) (res *Response, err error) {
		once.Do(func() { res, err = a.take(ctx, name) })
		return res, err
	}
}

func (a *Ahead) take(ctx context.Context, name string) (*Response, error) {
	a.mu.Lock()
	a.tidy(time.Now())
	e := a.by[name]
	a.mu.Unlock()
	if e == nil {
		return nil, nil
	}
	if !e.Waits {
		select {
		case <-e.head:
		default:
			return nil, nil // it isn't faster than a new one
		}
	}
	var late <-chan time.Time
	if e.Wait > 0 {
		t := time.NewTimer(e.Wait)
		defer t.Stop()
		late = t.C
	}
	select {
	case <-e.head:
	case <-e.done:
	case <-late:
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	a.Drop(name)
	select {
	case <-e.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if e.err != nil || e.Use != nil && !e.Use(e.res) {
		return nil, e.err
	}
	if e.Used != nil {
		e.Used()
	}
	return e.res, nil
}

// Speculative makes r the request for a page that a page's speculation rules
// name, for which purpose is what Sec-Purpose says. tags is Sec-Speculation-Tags.
func Speculative(r Request, purpose, tags string) Request {
	if r.Header == nil {
		r.Header = http.Header{}
	}
	r.Method, r.Mode, r.Dest, r.Unasked = http.MethodGet, "navigate", "document", true
	r.Header.Set("Sec-Purpose", purpose)
	if tags != "" {
		r.Header.Set("Sec-Speculation-Tags", tags)
	}
	return r
}

// forRule says that a speculation rule wants the page (Request.Priority has the
// eagerness).
func (m reqMeta) forRule() bool { return forRule(m.priority) }

func forRule(priority string) bool { return strings.HasPrefix(priority, "speculation_") }

// tastes are hints about the user's choices, which Chromium only knows of a
// frame that is going somewhere: AddPrefetchNavigationRequestClientHintsHeaders
// has none.
var tastes = []string{"Sec-Ch-Prefers-Color-Scheme", "Sec-Ch-Prefers-Reduced-Motion", "Sec-Ch-Prefers-Reduced-Transparency"}
