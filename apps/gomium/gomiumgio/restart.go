package gomiumgio

import (
	"cmp"
	"slices"

	"github.com/darianmavgo/gomium/web/cookies"
)

// The developer tools can restart the browser (chrome::AttemptRestart): what is read only
// when it starts, such as some flags, is read again. It is no new program here: all windows
// close, and when the last one is gone they open again.

// sitting is what is kept from one start of the browser to the next.
type sitting struct {
	windows []satWindow
	kept    map[string]satProfile // by name
}

type satWindow struct {
	closedEntry
	pins    int
	born    int
	front   bool
	profile *Profile
	open    func(target string, incognito bool, made func(*Window))
}

// satProfile is what a profile has only in memory.
type satProfile struct {
	closed   []closedEntry
	closedID int
	cookies  []cookies.Kept // that end with the session
}

// restart closes all windows of the browser and opens the normal ones again. Pages can have
// the person asked first; if they stay with one, there is no restart.
func (w *Window) restart() {
	ps := w.profile.in
	if ps == nil || w.opt.NewWindow == nil || w.opt.Close == nil {
		return // nobody could open them
	}
	ps.mu.Lock()
	going := ps.sitting != nil
	if !going {
		ps.sitting = &sitting{kept: map[string]satProfile{}}
	}
	ps.mu.Unlock()
	if !going {
		w.profile.exit()
	}
}

// sit notes the tabs of a window that closes for a restart, and reports false if there is none.
func (w *Window) sit() bool {
	ps := w.profile.in
	if ps == nil || w.profile.incognito {
		return false
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.sitting == nil {
		return false
	}
	sat := satWindow{closedEntry: closedEntry{window: true}, pins: w.pinned(), born: w.born, profile: w.profile, open: w.opt.NewWindow}
	for i, t := range w.tabs {
		k, ok := t.asClosed()
		if !ok {
			k = keptTab{trail: trail{history: []string{HomeURL}}}
		}
		if i == w.cur {
			sat.cur = i
		}
		sat.tabs = append(sat.tabs, k)
	}
	w.profile.winMu.Lock()
	sat.front = w.profile.front == w
	w.profile.winMu.Unlock()
	ps.sitting.windows = append(ps.sitting.windows, sat)
	return true
}

// stay is for when the person stays with a page: there is no restart, and the windows that
// are closed already can be reopened as others can.
func (ps *Profiles) stay() {
	if ps == nil {
		return
	}
	ps.mu.Lock()
	s := ps.sitting
	ps.sitting = nil
	ps.mu.Unlock()
	if s == nil {
		return
	}
	for _, sat := range s.windows {
		sat.profile.close(sat.closedEntry)
	}
}

// ended keeps what p has only in memory, if this is a restart. ps.mu is held.
func (ps *Profiles) ended(p *Profile) {
	if ps.sitting == nil || p.incognito {
		return
	}
	sat := satProfile{closed: p.recentlyClosed(), closedID: p.closedID}
	for _, c := range p.fetcher.Cookies.All() {
		if c.Expires.IsZero() {
			sat.cookies = append(sat.cookies, c)
		}
	}
	ps.sitting.kept[p.name] = sat
}

// begun gives p what ended kept of it. ps.mu is held.
func (ps *Profiles) begun(p *Profile) {
	sat, ok := ps.kept[p.name]
	if !ok {
		return
	}
	delete(ps.kept, p.name)
	p.closed, p.closedID = sat.closed, sat.closedID
	for _, c := range sat.cookies {
		p.fetcher.Cookies.Keep(c)
	}
}

// startAgain opens the windows again if w was the last one that closed for a restart.
func (w *Window) startAgain() {
	ps := w.profile.in
	if ps == nil {
		return
	}
	ps.mu.Lock()
	s := ps.sitting
	if s == nil || len(ps.open) > 0 {
		ps.mu.Unlock()
		return
	}
	ps.sitting, ps.kept = nil, s.kept
	if ps.Restarted != nil {
		ps.Restarted()
	}
	ps.mu.Unlock()
	if len(s.windows) == 0 { // there were only incognito ones
		w.opt.NewWindow(HomeURL, false, nil)
		return
	}
	// the one that the person used last comes last, and so in front
	slices.SortFunc(s.windows, func(a, b satWindow) int {
		if a.front != b.front {
			if a.front {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.born, b.born)
	})
	for _, sat := range s.windows {
		sat.open(HomeURL, false, func(to *Window) {
			to.fill(sat.closedEntry)
			for i := range min(sat.pins, len(to.tabs)) {
				to.tabs[i].pinned = true
			}
		})
	}
}
