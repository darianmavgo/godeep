package gomiumgio

import (
	"context"
	"sync/atomic"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/darianmavgo/gomium/web/content"
)

// The loudspeaker on a tab whose page is heard, and "Mute site"
// (chrome/browser/ui/tabs/alert, chrome/browser/ui/recently_audible_helper.h).

// siteSound is whether a site may be heard (ContentSettingsType::SOUND).
const siteSound = "sound"

const (
	soundKept  = 2 * time.Second // the loudspeaker stays that long after the last sound
	soundSteps = 1024            // samples from one look at the clock to the next
)

type tabSound struct {
	last atomic.Int64           // when the page last had something to hear, in Unix ms
	site atomic.Pointer[string] // of the page, or empty

	// Of the window's goroutine:
	url     string // whose site it is
	seen    int64  // toldSites.changes, when muted was found for the site known
	known   *string
	isMuted bool
}

// at notes the address of the page.
func (s *tabSound) at(url string) {
	if url != s.url || s.site.Load() == nil {
		site := siteOf(url)
		s.url = url
		s.site.Store(&site)
	}
}

func (s *tabSound) until() time.Time {
	if at := s.last.Load(); at != 0 {
		return time.UnixMilli(at).Add(soundKept)
	}
	return time.Time{}
}

// sound is Options.Sound for the pages of the tab: the tab knows when something
// is heard, and a muted site plays on without being heard.
func (w *Tab) sound() content.SoundFunc {
	play := w.opt.Sound
	if play == nil {
		return nil
	}
	return func(ctx context.Context, next func() (l, r float64, ok bool)) error {
		sites := &w.win.profile.sites
		n, loud, muted, seen := 0, false, false, int64(-1)
		var site *string
		return play(ctx, func() (float64, float64, bool) {
			if now, at := sites.changes.Load(), w.heardOf.site.Load(); now != seen || at != site {
				seen, site, muted = now, at, w.muted(ctx, at)
			}
			l, r, ok := next()
			loud = loud || l > 1e-4 || l < -1e-4 || r > 1e-4 || r < -1e-4
			if n++; loud && n >= soundSteps { // the first is told of late, by 20 ms
				now := time.Now()
				was := w.heardOf.until()
				w.heardOf.last.Store(now.UnixMilli())
				if now.After(was) {
					w.poke()
				}
				n, loud = 0, false
			}
			if muted {
				l, r = 0, 0
			}
			return l, r, ok
		})
	}
}

// muted is whether a site may not be heard.
func (w *Tab) muted(ctx context.Context, site *string) bool {
	return site != nil && *site != "" && w.win.profile.state(ctx, *site, siteSound) == "denied"
}

// soundIcon is the icon the tab has for its sound, or "".
func (w *Tab) soundIcon(gtx layout.Context) string {
	s := &w.heardOf
	until := s.until()
	if !gtx.Now.Before(until) {
		return ""
	}
	gtx.Execute(op.InvalidateCmd{At: until})
	if seen, site := w.win.profile.sites.changes.Load(), s.site.Load(); seen != s.seen || site != s.known {
		ctx, cancel := context.WithTimeout(w.ctx, time.Second)
		s.seen, s.known, s.isMuted = seen, site, w.muted(ctx, site)
		cancel()
	}
	if s.isMuted {
		return "volumeoff"
	}
	return "volumeup"
}

// muteItem is "Mute site" of a tab's menu.
func (w *Tab) muteItem() menuItem {
	site := siteOf(w.currentURL())
	ctx, cancel := context.WithTimeout(w.ctx, time.Second)
	defer cancel()
	label, answer, icon := "Mute site", "block", "volumeoff"
	if site != "" && w.win.profile.state(ctx, site, siteSound) == "denied" {
		label, answer, icon = "Unmute site", "allow", "volumeup"
	}
	return menuItem{label: label, icon: icon, off: site == "", act: func(layout.Context) { w.win.tell(site, []string{siteSound}, answer) }}
}
