package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/fetch"
)

// mediaNotes tells Options.MediaLog how the playback of one element goes. A
// player tells at most notesMost things and one line about its pace every
// paceEvery, so that a page can't fill the log.
type mediaNotes struct {
	log func(string)
	id  int

	mu   sync.Mutex
	told int

	// Only the page's goroutine:
	paced          time.Time
	shown, dropped int
	// Under the player's mu:
	last           time.Time     // when a picture was put up
	gap            time.Duration // the longest time one stayed, since the last line
}

// picture notes that a new picture is up while the video runs.
func (n *mediaNotes) picture(running bool) {
	now := time.Now()
	if running && !n.last.IsZero() {
		n.gap = max(n.gap, now.Sub(n.last))
	}
	if n.last = now; !running {
		n.last = time.Time{}
	}
}

const (
	notesMost = 60
	paceEvery = 10 * time.Second
)

func (n *mediaNotes) start(log func(string), id int) {
	n.log, n.id = log, id
	n.add("opened")
}

func (n *mediaNotes) add(format string, args ...any) {
	if n.log == nil {
		return
	}
	n.mu.Lock()
	n.told++
	told := n.told
	n.mu.Unlock()
	if told <= notesMost {
		n.log(fmt.Sprintf("video %d: ", n.id) + fmt.Sprintf(format, args...))
	}
}

// pace tells how many pictures were shown and left out since the last time.
func (n *mediaNotes) pace(pl *mediaPlayer) {
	if n.log == nil {
		return
	}
	now := time.Now()
	if n.paced.IsZero() {
		n.paced = now
	}
	past := now.Sub(n.paced)
	if past < paceEvery {
		return
	}
	pl.mu.Lock()
	shown, dropped, at := pl.shown, pl.dropped, pl.now()
	gap := n.gap
	n.gap = 0
	stock := pl.stockLocked(at)
	pl.mu.Unlock()
	n.log(fmt.Sprintf("video %d: at %.1f s: %.1f pictures a second, %d left out, one up for %d ms at most; %s", n.id, at.Seconds(),
		float64(shown-n.shown)/past.Seconds(), dropped-n.dropped, gap.Milliseconds(), stock))
	n.paced, n.shown, n.dropped = now, shown, dropped
}

// where is the clock.
func (pl *mediaPlayer) where() time.Duration {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	return pl.now()
}

// stock tells how far each stream reaches from t on.
func (pl *mediaPlayer) stock(t time.Duration) string {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	return pl.stockLocked(t)
}

func (pl *mediaPlayer) stockLocked(t time.Duration) string {
	var out []string
	for _, b := range pl.bufs {
		left := time.Duration(0)
		for r := b.buffered(); len(r) > 0; r = r[2:] {
			if t >= r[0]-gapAllowed && t < r[1] {
				left = r[1] - t
			}
		}
		out = append(out, fmt.Sprintf("%s for %.1f s", b.kind(), left.Seconds()))
	}
	return strings.Join(out, ", ") + fmt.Sprintf(", %d pictures decoded", len(pl.frames))
}

func (b *mediaBuffer) kind() string {
	if b.audio {
		return "sound"
	}
	return "pictures"
}

func errOr(err error, or string) string {
	if err == nil {
		return or
	}
	return noAddress(err.Error())
}

// noAddress is s without the addresses in it.
func noAddress(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		if strings.Contains(w, "://") {
			words[i] = "…"
		}
	}
	return strings.Join(words, " ")
}

// noteFailed writes to the log that a script's request failed. The Developer
// Tools have its address and the whole answer.
func (p *Page) noteFailed(e NetworkEntry, start time.Time, err error) {
	const most = 20
	if p.mediaLog == nil || p.failedNotes >= most || err != nil && errors.Is(err, context.Canceled) {
		return
	}
	p.failedNotes++
	what := fmt.Sprintf("answered with status %d", e.Status)
	if why := reasonOf([]byte(e.ResBody)); why != "" {
		what += ": " + why
	}
	if err != nil {
		what = "failed"
		var in *url.Error // which tells the address
		if errors.As(err, &in) {
			err = in.Err
		}
		if !errors.Is(err, fetch.ErrCORS) {
			what += ": " + noAddress(err.Error())
		} else {
			what += ": " + fetch.ErrCORS.Error()
		}
	}
	what = fmt.Sprintf("request %s %s; sent %s, took %d ms, %d bytes", e.Method, what, start.Format("15:04:05.000"), e.DurationMS, e.Bytes)
	if names := parameters(e.URL); names != "" {
		what += "; parameters " + names
	}
	p.mediaLog(what)
}

// reasonOf is the reason in an error answer of the form that Google's servers
// give ({"error": {"message", "status", …}}), for the log: the plain words and
// the names of fields. A value may tell who asked, so none is kept.
func reasonOf(answer []byte) string {
	var a struct {
		Error struct {
			Message string
			Status  string
			Details []struct {
				Reason          string
				FieldViolations []struct{ Field string }
			}
		}
	}
	if len(answer) > 64<<10 || json.Unmarshal(answer, &a) != nil {
		return ""
	}
	e := a.Error
	said := []string{e.Status}
	said = append(said, strings.Fields(e.Message)...)
	for _, d := range e.Details {
		said = append(said, d.Reason)
		for _, v := range d.FieldViolations {
			said = append(said, "'"+v.Field+"'")
		}
	}
	const most = 40
	var out []string
	for _, w := range said {
		switch {
		case w == "" || w == "''":
			continue
		case !plainWord.MatchString(w):
			w = "…"
		}
		if w == "…" && len(out) > 0 && out[len(out)-1] == w {
			continue
		}
		if out = append(out, w); len(out) == most {
			break
		}
	}
	return strings.Join(out, " ")
}

// plainWord is a word, or the quoted path of a field.
var plainWord = regexp.MustCompile(`^(\(?[A-Za-z_]{1,32}[.,:;)]{0,2}|'[A-Za-z_]{1,32}(\.[A-Za-z_]{1,32}|\[\d{1,3}\])*'[.,:;]?|\(?TYPE_[A-Z0-9]{1,10}[),]{0,2})$`)

// parameters is the names of the parameters in an address, without values.
func parameters(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	var names []string
	for name := range u.Query() {
		if len(name) <= 24 && paramName.MatchString(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return strings.Join(names[:min(len(names), 50)], ",")
}

var paramName = regexp.MustCompile(`^[A-Za-z_]+$`)
