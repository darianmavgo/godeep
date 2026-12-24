package gomiumgio

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// A site may have one file saved for each time the user does something in its
// page. For more it is asked whether it may (chrome/browser/download/
// download_request_limiter.cc).

const (
	automaticDownloads = "automatic-downloads"
	// downloadsAtOnce is how many an allowed site may start before it's asked again.
	downloadsAtOnce = 50
)

type downloadState int

const (
	downloadOne downloadState = iota
	downloadAsk
	downloadAll
	downloadNone
)

// downloadLimits are a tab's.
type downloadLimits struct {
	mu     sync.Mutex
	count  int
	of     map[string]downloadState // by the site that starts them
	used   int64                    // the last thing the user did that counted
	asking int                      // questions that wait for an answer
	page   context.Context          // of the page shown, for its questions
	leave  context.CancelFunc

	saved []*downloadResult // that the window has yet to tell of
}

var errDownloads = errors.New("the site isn't allowed to download several files")

// clear forgets everything: the user goes elsewhere.
func (d *downloadLimits) clear() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.count, d.of = 0, nil
}

// left ends the questions of the page that was shown.
func (d *downloadLimits) left() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.leave != nil {
		d.leave()
		d.page, d.leave = nil, nil
	}
}

// interacted is that the user did something: one more is free. mu is held.
func (d *downloadLimits) interacted(setting func(site string) string) {
	d.count = 0
	for site, s := range d.of {
		if s != downloadAll && s != downloadNone && setting(site) != "denied" {
			delete(d.of, site)
		}
	}
}

// next is whether site may save a file now, or only once the person allows it.
// setting is what it was told before: granted, denied or prompt. mu is held.
func (d *downloadLimits) next(site, setting string) (may, ask bool) {
	if d.of == nil {
		d.of = map[string]downloadState{}
	}
	if site == "null" {
		setting = "denied"
	}
	state := d.of[site]
	switch {
	case setting == "denied" && state == downloadAll:
		state = downloadOne
	case setting == "granted" && state == downloadNone:
		state = downloadAll
	}
	switch state {
	case downloadAll:
		d.of[site] = downloadAll
		if d.count > 0 && d.count%downloadsAtOnce == 0 {
			d.of[site] = downloadAsk
		}
		d.count++
		return true, false
	case downloadOne:
		if d.count == 0 || setting == "granted" {
			d.count++
			d.of[site] = downloadAsk
			return true, false
		}
	case downloadNone:
		return false, false
	}
	switch setting {
	case "granted":
		d.count++
		d.of[site] = downloadAll
		return true, false
	case "denied":
		d.of[site] = downloadNone
		return false, false
	}
	d.count++
	d.of[site] = downloadAsk
	return false, true
}

// maySave reports whether what from led to at address may be saved. It waits for
// the person's answer if there is a question.
func (w *Tab) maySave(ctx context.Context, from content.Referral, address string) bool {
	site := from.Origin
	if site == "" { // the user's own wish
		site = siteOf(address)
	}
	setting := func(site string) string { return w.win.state(ctx, site, automaticDownloads) }
	d := &w.downloads
	told := setting(site)
	d.mu.Lock()
	if d.asking == 0 && (from.Origin == "" || from.Used > d.used) {
		d.used = max(d.used, from.Used)
		d.interacted(setting)
	}
	may, ask := d.next(site, told)
	if !ask {
		d.mu.Unlock()
		return may
	}
	if d.page == nil {
		d.page, d.leave = context.WithCancel(w.ctx)
	}
	page := d.page
	d.asking++
	d.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(page, cancel)()
	may = w.ask(ctx, site, automaticDownloads)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asking--
	if ctx.Err() == nil && d.of != nil {
		d.of[site] = downloadNone
		if may {
			d.of[site] = downloadAll
		}
	}
	return may
}

// saved saves the answer res from address, which from led to.
func (w *Tab) saved(ctx context.Context, from content.Referral, name, address string, res *fetch.Response) *downloadResult {
	if w.opt.SaveDownload != nil && !w.maySave(ctx, from, address) {
		return &downloadResult{filename: downloadFilename(res.Header.Get("Content-Disposition"), name, address, fetch.ContentType(res.Header)), size: len(res.Body), err: errDownloads}
	}
	dl := w.store(ctx, name, address, res)
	dl.from = ledBy(from)
	return dl
}

// store is saved without asking anybody.
func (w *Tab) store(ctx context.Context, name, address string, res *fetch.Response) *downloadResult {
	cd, ct := res.Header.Get("Content-Disposition"), fetch.ContentType(res.Header)
	dl := &downloadResult{filename: downloadFilename(cd, name, address, ct), size: len(res.Body), url: address, kind: ct}
	if w.opt.SaveDownload == nil {
		dl.err = errors.New("there is no place to save it")
	} else {
		dl.path, dl.err = w.opt.SaveDownload(ctx, dl.filename, res.Body)
	}
	if dl.err != nil {
		dl.why = "Download error"
	}
	return dl
}

// save saves what a link with the attribute download leads to. The page stays,
// and so do other downloads.
func (w *Tab) save(a content.WindowAsk) {
	w.getFile(a, fetch.Request{}, func(name, at string, res *fetch.Response) *downloadResult {
		return w.saved(w.ctx, a.From, name, at, res)
	})
}

// getFile gets what a is about, with what r says of the request, and has keep
// save it.
func (w *Tab) getFile(a content.WindowAsk, r fetch.Request, keep func(name, at string, res *fetch.Response) *downloadResult) {
	f, start := w.win.ensureFetcher(), time.Now()
	w.opt.Go("gomium-download", func() {
		res := a.Blob
		if res == nil {
			var err error
			r.Method, r.URL, r.Mode, r.Dest = http.MethodGet, a.URL, "navigate", "document"
			r.InitiatorOrigin, r.Referrer, r.Unasked = a.From.Origin, a.From.Referrer, a.From.Alone
			res, err = f.Do(w.ctx, r)
			var se *fetch.StatusError
			if res == nil || err != nil {
				why := ""
				if errors.As(err, &se) {
					err, why = errors.New("the server has no such file"), "No file"
				}
				w.tell(&downloadResult{filename: downloadFilename("", a.Name, a.URL, ""), err: err, url: a.URL, from: ledBy(a.From), why: why, start: start})
				return
			}
		}
		at := a.URL
		if res.URL != "" {
			at = res.URL
		}
		dl := keep(a.Name, at, res)
		dl.start = start
		w.tell(dl)
	})
}

// tell has the window tell of a download.
func (w *Tab) tell(dl *downloadResult) {
	w.downloads.mu.Lock()
	w.downloads.saved = append(w.downloads.saved, dl)
	w.downloads.mu.Unlock()
	w.poke()
}

func (w *Tab) tellSaved() {
	w.downloads.mu.Lock()
	all := w.downloads.saved
	w.downloads.saved = nil
	w.downloads.mu.Unlock()
	for _, dl := range all {
		w.showDownloadToast(dl)
	}
}
