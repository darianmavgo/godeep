package gomiumgio

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/fetch"
)

// Files on their way (components/download). They are the profile's: they go on
// when their tab is closed, and end with the last window.

// DownloadFile is a file that is being saved. It has another name until it is whole.
type DownloadFile interface {
	Write(p []byte) (int, error)
	// Keep ends it and gives it its name. path is where it is.
	Keep() (path string, err error)
	// Drop deletes it.
	Drop()
}

var (
	errCanceled = errors.New("the person canceled it")
	errPlace    = errors.New("there is no place to save it")
)

const whyCanceled = "Canceled"

// arrival is a file on its way.
type arrival struct {
	id  int64 // below 0: chrome://downloads has saved ones by their ids
	of  *downloadResult
	ctx context.Context
	end context.CancelFunc
	out DownloadFile
	say *content.DownloadTold // to the developer tools

	mu         sync.Mutex
	got, total int64 // total 0: nobody knows
	rate       rate
	waits      chan struct{} // it is paused until this is closed
	canceled   bool
	ended      bool
	opens      bool // when it is done
}

// arrivals are a profile's.
type arrivals struct {
	mu   sync.Mutex
	ctx  context.Context
	end  context.CancelFunc
	list []*arrival // the newest first
	last int64
	idle chan struct{} // closed once there are none; nil: nobody waits
}

// context is what they all end with.
func (ts *arrivals) context() context.Context {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.ctx == nil {
		ts.ctx, ts.end = context.WithCancel(context.Background())
	}
	return ts.ctx
}

func (ts *arrivals) now() []*arrival {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return slices.Clone(ts.list)
}

func (ts *arrivals) find(id int64) *arrival {
	for _, t := range ts.now() {
		if t.id == id {
			return t
		}
	}
	return nil
}

func (ts *arrivals) add(t *arrival) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.last--
	t.id = ts.last
	ts.list = slices.Insert(ts.list, 0, t)
}

func (ts *arrivals) drop(t *arrival) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.list = slices.DeleteFunc(ts.list, func(o *arrival) bool { return o == t })
	if len(ts.list) == 0 && ts.idle != nil {
		close(ts.idle)
		ts.idle = nil
	}
}

// close ends them all, and waits for that until ctx ends.
func (ts *arrivals) close(ctx context.Context) {
	ts.mu.Lock()
	if ts.end != nil {
		ts.end()
	}
	var idle chan struct{}
	if len(ts.list) > 0 {
		idle = make(chan struct{})
		ts.idle = idle
	}
	ts.mu.Unlock()
	if idle != nil {
		select {
		case <-idle:
		case <-ctx.Done():
		}
	}
}

// begins starts to save the file that head is the head of. ctx is its own, and end
// ends that. nil: dl says why not.
func (w *Tab) begins(ctx context.Context, end context.CancelFunc, dl *downloadResult, head *fetch.Response) *arrival {
	ts := &w.win.profile.arrivals
	t := &arrival{of: dl, ctx: ctx, end: end, total: int64(head.WireBytes)}
	all := w.win.profile.shared.Downloads()
	t.say = all.Begin(content.Download{Tab: w.seat.ID(), Frame: cmp.Or(dl.again.From.Frame, w.seat.ID()), URL: dl.url, Name: dl.filename, Total: t.total}, t.cancel)
	switch way := all.Way(); {
	case way.How == "deny":
		dl.err, dl.why = errCanceled, whyCanceled
	case way.How != "" && w.opt.DownloadTo != nil:
		if way.How == "allowAndName" {
			dl.filename = t.say.ID()
		}
		t.out, dl.err = w.opt.DownloadTo(ctx, way.Folder, dl.filename)
	case way.How != "":
		dl.err = errPlace
	case w.opt.CreateDownload != nil:
		t.out, dl.err = w.opt.CreateDownload(ctx, dl.filename)
	case w.opt.SaveDownload != nil:
		t.out = &heldFile{keep: func(b []byte) (string, error) { return w.opt.SaveDownload(ctx, dl.filename, b) }}
	default:
		dl.err = errPlace
	}
	if dl.err != nil {
		dl.why = cmp.Or(dl.why, "Download error")
		t.say.Ends("", 0)
		end()
		return nil
	}
	dl.on = t
	ts.add(t)
	w.tell(dl)
	return t
}

// Write waits while the arrival is paused.
func (t *arrival) Write(p []byte) (int, error) {
	for {
		t.mu.Lock()
		wait := t.waits
		t.mu.Unlock()
		if wait == nil {
			break
		}
		select {
		case <-wait:
		case <-t.ctx.Done():
			return 0, t.ctx.Err()
		}
	}
	if err := t.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := t.out.Write(p)
	t.mu.Lock()
	t.got += int64(n)
	t.rate.add(int64(n), time.Now())
	got := t.got
	t.mu.Unlock()
	t.say.Got(got)
	if err != nil {
		return n, fileError{err}
	}
	return n, nil
}

// take is Write for who has no use for its count.
func (t *arrival) take(p []byte) error { _, err := t.Write(p); return err }

// fileError is of the disk, not of the network.
type fileError struct{ error }

func (e fileError) Unwrap() error { return e.error }

// ends keeps the file, or with an err drops it, and tells the window.
func (w *Tab) ends(t *arrival, err error) {
	dl := *t.of
	t.mu.Lock()
	if t.canceled {
		err = errCanceled
	}
	dl.size = int(t.got)
	t.mu.Unlock()
	if err == nil {
		if dl.path, err = t.out.Keep(); err != nil {
			err = fileError{err}
		}
	} else {
		t.out.Drop()
	}
	var disk fileError
	switch dl.err = err; {
	case errors.Is(err, errCanceled), errors.Is(err, context.Canceled):
		dl.err, dl.why = errCanceled, whyCanceled
	case errors.As(err, &disk):
		dl.why = "Download error"
	}
	t.mu.Lock()
	t.ended = true
	t.mu.Unlock()
	t.end()
	t.say.Ends(dl.path, int64(dl.size))
	w.tell(&dl)
	w.win.profile.arrivals.drop(t)
}

func (t *arrival) cancel() {
	t.mu.Lock()
	t.canceled = true
	t.mu.Unlock()
	t.end()
}

// pause stops it, or has it go on.
func (t *arrival) pause(on bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if on == (t.waits != nil) {
		return
	}
	if on {
		t.waits = make(chan struct{})
		return
	}
	close(t.waits)
	t.waits, t.rate = nil, rate{}
}

// progress is how far a arrival has come.
type progress struct {
	got, total    int64
	speed         int64 // bytes a second
	paused, ended bool
	opens         bool
}

func (t *arrival) progress(now time.Time) progress {
	t.mu.Lock()
	defer t.mu.Unlock()
	p := progress{got: t.got, total: t.total, paused: t.waits != nil, ended: t.ended, opens: t.opens}
	if p.got > p.total { // what it said was of the packed bytes
		p.total = 0
	}
	if !p.paused {
		p.speed = t.rate.perSecond(now)
	}
	return p
}

// part is from 0 to 1, or below 0 if nobody knows.
func (p progress) part() float32 {
	if p.total <= 0 {
		return -1
	}
	return float32(float64(p.got) / float64(p.total))
}

// left is the time that is left, if that can be told.
func (p progress) left() (time.Duration, bool) {
	if p.total <= 0 || p.speed <= 0 {
		return 0, false
	}
	return time.Duration((p.total-p.got)/p.speed) * time.Second, true
}

// bubble is what the list under the button says
// (BubbleStatusTextBuilder::GetInProgressStatusText).
func (p progress) bubble() string {
	size := formatBytes(p.got, p.got)
	if p.total > 0 {
		size = number(formatBytes(p.got, p.total)) + "/" + formatBytes(p.total, p.total)
	}
	left, known := p.left()
	switch {
	case p.paused:
		return size + " • Paused"
	case p.opens && known:
		return "↓ " + size + " • Opening in " + duration(left, false) + "..."
	case p.opens:
		return size + " • Opening when complete"
	case known:
		return "↓ " + size + " • " + duration(left, false) + " left"
	case p.got == 0:
		return size + " • Starting..."
	}
	return "↓ " + size
}

// page is what chrome://downloads says (DownloadItemModel::GetTabProgressStatusText).
func (p progress) page() string {
	size := formatBytes(p.got, p.got)
	if p.total > 0 {
		size += " of " + formatBytes(p.total, p.total)
	}
	speed := formatBytes(p.speed, p.speed) + "/s - "
	left, known := p.left()
	switch {
	case p.paused:
		return speed + size + ", Paused"
	case known:
		return speed + size + ", " + duration(left, true) + " left"
	}
	return speed + size
}

// formatBytes is n in the unit that of has (ui::FormatBytesWithUnits).
func formatBytes(n, of int64) string {
	units, div := []string{"B", "KB", "MB", "GB", "TB"}, 1.0
	i := 0
	for ; i < len(units)-1 && float64(of) >= div*1024; i++ {
		div *= 1024
	}
	v := float64(n) / div
	if i > 0 && v < 100 && (v > 0 || n > 0) {
		return fmt.Sprintf("%.1f %s", v, units[i])
	}
	return fmt.Sprintf("%.0f %s", v, units[i])
}

// number is a size without its unit.
func number(s string) string {
	n, _, _ := strings.Cut(s, " ")
	return n
}

// duration is ui::TimeFormat's, long or short.
func duration(d time.Duration, short bool) string {
	n, one, many := int((d + time.Second/2).Seconds()), "second", "seconds"
	if short {
		one, many = "sec", "secs"
	}
	switch {
	case d >= 24*time.Hour-30*time.Minute:
		n, one, many = int((d+12*time.Hour)/(24*time.Hour)), "day", "days"
	case d >= time.Hour-30*time.Second:
		n, one, many = int((d+30*time.Minute)/time.Hour), "hour", "hours"
	case d >= time.Minute-time.Second/2:
		n, one, many = int((d+30*time.Second)/time.Minute), "minute", "minutes"
		if short {
			one, many = "min", "mins"
		}
	}
	if n == 1 {
		many = one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// rate is how much came in each of the last ten seconds (RateEstimator).
type rate struct {
	first time.Time // when the oldest of them began
	in    []int64
}

func (r *rate) clear(now time.Time) {
	at := int(now.Sub(r.first) / time.Second)
	if r.first.IsZero() || at < 0 || at >= 20 {
		r.first, r.in, at = now, nil, 0
	}
	for len(r.in) <= at {
		r.in = append(r.in, 0)
	}
	if old := len(r.in) - 10; old > 0 {
		r.in = slices.Delete(r.in, 0, old)
		r.first = r.first.Add(time.Duration(old) * time.Second)
	}
}

func (r *rate) add(n int64, now time.Time) {
	r.clear(now)
	r.in[len(r.in)-1] += n
}

func (r *rate) perSecond(now time.Time) int64 {
	r.clear(now)
	sum := int64(0)
	for _, n := range r.in {
		sum += n
	}
	return sum / int64(len(r.in))
}

// heldFile is a file in memory, where nothing else is there for it.
type heldFile struct {
	bytes.Buffer
	keep func([]byte) (string, error)
}

func (f *heldFile) Keep() (string, error) { return f.keep(f.Bytes()) }
func (f *heldFile) Drop()                 { f.Buffer = bytes.Buffer{} }

// named is what is to be known of the file at address, of which head is the head.
func named(a content.WindowAsk, address string, head *fetch.Response, start time.Time) *downloadResult {
	ct := fetch.ContentType(head.Header)
	return &downloadResult{filename: downloadFilename(head.Header.Get("Content-Disposition"), a.Name, address, ct), url: address, kind: ct, from: ledBy(a.From), start: start, again: a}
}

// transferred saves the rest of in, a page's answer that is a file, beside what
// the tab does. from led to it by req. frame is the one that it was for, "" the tab.
func (w *Tab) transferred(ctx context.Context, in *content.Incoming, head *fetch.Response, req fetch.Request, from content.Referral, address, frame string, start time.Time) *downloadResult {
	a := content.WindowAsk{URL: address, From: from}
	a.From.Frame = frame
	if cmp.Or(req.Method, http.MethodGet) != http.MethodGet {
		a.URL = "" // to ask again would send the form again
	}
	dl := named(a, address, head, start)
	if (w.opt.CreateDownload != nil || w.opt.SaveDownload != nil) && !w.maySave(ctx, from, address) {
		in.Stop()
		dl.err = errDownloads
		return dl
	}
	its, end := context.WithCancel(w.win.profile.arrivals.context())
	t := w.begins(its, end, dl, head)
	if t == nil {
		in.Stop()
		return dl
	}
	w.opt.Go("gomium-download", func() { w.ends(t, in.Rest(t.ctx, t.take)) })
	return dl
}

// tryAgain gets a file again that didn't come.
func (w *Tab) tryAgain(a content.WindowAsk) {
	w.getFile(a, fetch.Request{Cache: "no-cache"}, false)
}
