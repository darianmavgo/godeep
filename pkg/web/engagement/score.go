package engagement

import (
	"context"
	"maps"
	"net/url"
	"sync"
	"time"

	"godeep/pkg/settings"
	"godeep/pkg/web/fetch"
)

// Package is where the scores are kept in godeep.db, by origin.
const Package = "godeep/pkg/web/engagement"

// Chromium's numbers: media_engagement_score.cc.
const (
	minVisits = 20 // fewer count as that many
	highFrom  = 0.3
	highUntil = 0.2 // once it's high
	keptFor   = 90 * 24 * time.Hour
)

// Score is how often a site was visited, and in how many of the visits media
// was heard.
type Score struct {
	Visits int       `json:"visits"`
	Heard  int       `json:"heard"`
	High   bool      `json:"high"`
	Last   time.Time `json:"last"` // changed
}

func (s Score) add(visits, heard int, now time.Time) Score {
	s.Visits, s.Heard, s.Last = s.Visits+visits, s.Heard+heard, now
	from := highFrom
	if s.High {
		from = highUntil
	}
	s.High = float64(s.Heard)/float64(max(s.Visits, minVisits)) >= from
	return s
}

// Index has the scores.
type Index struct {
	mu     sync.Mutex
	st     *settings.Store // nil: they are only in own
	own    map[string]Score
	pruned bool
	now    func() time.Time
}

// New returns the scores in st, or none, which are not kept, if that is nil.
func New(st *settings.Store) *Index {
	return &Index{st: st, own: map[string]Score{}, now: time.Now}
}

func (x *Index) table() settings.Table[Score] { return settings.ForPackage[Score](x.st, Package) }

func (x *Index) get(ctx context.Context, origin string) Score {
	s := x.own[origin]
	if x.st != nil {
		s, _, _ = x.table().Get(ctx, origin) // without it the site is a new one
	}
	if x.now().Sub(s.Last) > keptFor {
		return Score{}
	}
	return s
}

// add counts visits to a site, and those in which something was heard.
func (x *Index) add(ctx context.Context, origin string, visits, heard int) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	s := x.get(ctx, origin).add(visits, heard, x.now())
	if x.st == nil {
		x.own[origin] = s
		return nil
	}
	if !x.pruned {
		x.pruned = true
		all, _ := x.table().Map(ctx)
		for o, s := range all {
			if x.now().Sub(s.Last) > keptFor {
				_ = x.table().Delete(ctx, o)
			}
		}
	}
	return x.table().Put(ctx, origin, s)
}

// Forget forgets the sites last counted since t, or with the zero time all.
func (x *Index) Forget(ctx context.Context, t time.Time) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	maps.DeleteFunc(x.own, func(_ string, s Score) bool { return !s.Last.Before(t) })
	if x.st == nil {
		return nil
	}
	all, err := x.table().Map(ctx)
	for o, s := range all {
		if err == nil && !s.Last.Before(t) {
			err = x.table().Delete(ctx, o)
		}
	}
	return err
}

// High reports whether the user often plays media on the site of u, or, if
// that isn't known yet, whether people do.
func (x *Index) High(ctx context.Context, u *url.URL) bool {
	origin, ok := site(u)
	if !ok {
		return false
	}
	x.mu.Lock()
	s := x.get(ctx, origin)
	x.mu.Unlock()
	return s.High || s.Visits < minVisits && Listed(u)
}

func site(u *url.URL) (origin string, ok bool) {
	if u == nil || u.Scheme != "https" && u.Scheme != "http" {
		return "", false
	}
	return fetch.Origin(u), true
}

// Visit is the time that a tab is on a site. The tabs that are opened from it,
// on the same site, share it. The nil Visit is one of nothing that counts.
type Visit struct {
	origin string

	mu            sync.Mutex
	tabs          int
	counted, told bool
}

// Go is the visit of a tab that goes to u from the visit v, opened from a tab
// with the visit opener. left is what v still has to have counted.
func (v *Visit) Go(u *url.URL, opener *Visit) (now *Visit, left func(context.Context, *Index) error) {
	origin, ok := site(u)
	if v != nil && ok && v.origin == origin {
		return v, nil
	}
	left = v.Leave()
	if !ok {
		return nil, left
	}
	if opener != nil && opener.origin == origin && opener.join() {
		return opener, left
	}
	return &Visit{origin: origin, tabs: 1}, left
}

func (v *Visit) join() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.tabs == 0 {
		return false
	}
	v.tabs++
	return true
}

// Leave is the end of the visit for a tab. The last one's counts, by what it
// returns; nil if there is nothing to count.
func (v *Visit) Leave() func(context.Context, *Index) error {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.tabs--; v.tabs != 0 || v.counted {
		return nil
	}
	v.counted = true
	return func(ctx context.Context, x *Index) error { return x.add(ctx, v.origin, 1, 0) }
}

// Heard is that media was heard in the visit, which counts once.
func (v *Visit) Heard() func(context.Context, *Index) error {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.told {
		return nil
	}
	n := 1
	if v.counted {
		n = 0
	}
	v.told, v.counted = true, true
	return func(ctx context.Context, x *Index) error { return x.add(ctx, v.origin, n, 1) }
}
