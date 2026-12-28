package gomiumgio

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/devtools"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/search"
)

// loadTarget loads target for a tab: a built-in page, or an answer of the web
// or a file, which is shown (HTML, text, pictures) or else saved.
func (w *Tab) loadTarget(ctx, load context.Context, target string, from content.Referral, by search.By, engine search.Engine, view viewSize, fallbackBM []settings.WebBookmark, fallbackHist []settings.WebHistoryEntry, seq int, push bool) (page *content.Page, dl *downloadResult, rawSize int, finalTarget string, err error) {
	f := w.webFetcher(ctx)
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		trimmed = HomeURL
	}
	if bare, _, _ := strings.Cut(trimmed, "#"); strings.EqualFold(strings.SplitN(bare, "?", 2)[0], "about:blank") {
		opt := w.pageOptions(ctx, load, view, f, w.onLive(ctx, seq, "", push))
		opt.ByBrowser = !from.ByPage() && !w.seat.Scripted()
		p, err := content.LoadHTMLWithOptions(ctx, trimmed, "<!doctype html>"+w.seat.Written(), opt)
		return p, nil, 0, trimmed, err
	}
	if trimmed == devtools.TraceApp && fromTools(from) {
		p, err := w.loadTrace(ctx, load, view, seq, push)
		return p, nil, 0, trimmed, err
	}
	if isBuiltInURL(trimmed) {
		w.win.awaitHistory(ctx)
		st := w.opt.Store
		if isBookmarks(trimmed) {
			st = w.win.saved
		}
		p, n, err := loadBuiltInPage(ctx, trimmed, view.w, view.h, f, st, fallbackBM, fallbackHist, w.pal.light, w.poke, w.spawnFor(ctx, "gomium-subresource"), w.seat, w.opt.Files, w.win.profile.allTold, w.win.incognito(), w.win.profile.arrivals.now)
		return p, nil, n, trimmed, err
	}
	readLocal := os.ReadFile
	existsLocal := func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && !st.IsDir()
	}
	if w.opt.ReadFile != nil {
		readLocal = func(p string) ([]byte, error) { return w.opt.ReadFile(ctx, p) }
		existsLocal = func(p string) bool {
			_, err := w.opt.ReadFile(ctx, p)
			return err == nil
		}
	}
	of, source := trimmed, fetch.SchemeOf(trimmed) == "view-source"
	if source {
		of = trimmed[len("view-source:"):]
	}
	searched := false
	norm := normalizeAddressBarTarget(of, existsLocal, func(q string) string {
		searched = true
		return engine.URL(q, by)
	})

	if source && (isBuiltInURL(norm) || searched) {
		return nil, nil, 0, trimmed, fmt.Errorf("there is no source to show of %s", of)
	}
	switch s := fetch.SchemeOf(norm); s {
	case "about":
		return nil, nil, 0, norm, errNoPage
	case "view-source", "javascript", "mailto", "tel":
		return nil, nil, 0, norm, errScheme
	case "http", "https", "data", "blob":
		ask := fetch.Request{Method: http.MethodGet, URL: norm, Cache: view.cache}
		if from.Origin != "" || from.Referrer != "" { // without an origin a tool has given it
			ask.Mode, ask.Dest, ask.InitiatorOrigin, ask.Referrer = "navigate", "document", from.Origin, from.Referrer
			ask.Unasked, ask.By = from.Alone, from.By
			if view.cache == "" && !source {
				bare, _, _ := strings.Cut(norm, "#")
				ask.Ahead = from.Ahead.Take(bare)
			}
		} else if view.cache == "" && !source {
			ask.Ahead = w.win.early.Take(engine.Same(norm))
		}
		load = w.device.Load().Context(load, fetch.Screen{Width: view.w, Height: view.h, Ratio: view.scale, Dark: true, Calm: css.ReducedMotion()}) // as pageOptions
		if f.Mode().Bool("preference.https_only_mode_enabled") {
			load = fetch.WithUpgrades(load)
		}
		if source {
			res, err := f.Do(load, ask)
			if res == nil || err != nil && len(res.Body) == 0 {
				return nil, nil, 0, "view-source:" + norm, err
			}
			return w.loadSource(ctx, load, norm, res, view, seq, push)
		}
		return w.loadWeb(ctx, load, ask, from, view, seq, push)
	}

	localPath := strings.TrimPrefix(norm, "file://")
	if u, err := url.Parse(norm); err == nil && u.Scheme == "file" {
		localPath = u.Path
		if len(localPath) >= 3 && localPath[0] == '/' && localPath[2] == ':' {
			localPath = localPath[1:]
		}
		localPath = filepath.FromSlash(localPath)
	}
	raw, err := readLocal(localPath)
	if err != nil {
		return nil, nil, 0, norm, err
	}
	pageURL := localFileURL(localPath)
	if strings.HasPrefix(norm, "file:") {
		pageURL = withFragment(pageURL, norm)
	}
	ct := fileType(localPath)
	if source {
		return w.loadSource(ctx, load, pageURL, &fetch.Response{Header: http.Header{"Content-Type": {ct}}, Body: raw}, view, seq, push)
	}
	if !content.Shown(ct, raw) {
		return nil, nil, 0, norm, fmt.Errorf("%s isn't a page, a picture, a film, a sound or text", localPath)
	}
	opt := w.pageOptions(ctx, load, view, f, w.onLive(ctx, seq, norm, push))
	markup := opt.ShowAnswer(http.Header{"Content-Type": {ct}}, pageURL, raw)
	opt.Header = nil
	p, err := content.LoadHTMLWithOptions(ctx, pageURL, markup, opt)
	if p != nil {
		p.PrependNetwork(content.NetworkEntry{Kind: "document", Method: http.MethodGet, URL: pageURL, Status: http.StatusOK, Bytes: len(raw)})
	}
	return p, nil, len(raw), norm, err
}

// loadSource shows res, the answer from address, as text.
func (w *Tab) loadSource(ctx, load context.Context, address string, res *fetch.Response, view viewSize, seq int, push bool) (*content.Page, *downloadResult, int, string, error) {
	at := "view-source:" + address
	p, err := content.LoadSource(ctx, address, res, w.pageOptions(ctx, load, view, w.webFetcher(ctx), w.onLive(ctx, seq, at, push)))
	return p, nil, len(res.Body), at, err
}

// errStays is of an answer that says that the tab is to stay where it is.
var errStays = errors.New("there is no new document")

// loadWeb loads the answer to req, which from led to.
func (w *Tab) loadWeb(ctx, load context.Context, req fetch.Request, from content.Referral, view viewSize, seq int, push bool) (page *content.Page, dl *downloadResult, rawSize int, finalTarget string, err error) {
	f := w.webFetcher(ctx)
	start := time.Now()
	in := content.NewIncoming()
	in.Files = true
	in.OnHead = func() {
		if ctx.Err() == nil {
			w.answered.Store(true)
		}
	}
	opt := w.pageOptions(ctx, load, view, f, w.onLive(ctx, seq, "", push))
	fetchPage := opt.FetchPage(in)
	w.spawnFor(ctx, "gomium-document")(func(context.Context) { fetchPage(load, req) })
	res, whole, ferr := in.Begin(load, func(head *fetch.Response, start []byte) bool {
		return !isDownloadResponse(fetch.ContentType(head.Header), head.Header.Get("Content-Disposition"), start)
	})
	if ferr == nil && ctx.Err() == nil {
		w.answered.Store(true) // OnHead is not told of what the cache has
	}
	dur := time.Since(start)
	var se *fetch.StatusError
	if ferr != nil && !(errors.As(ferr, &se) && res != nil && len(res.Body) > 0) {
		return nil, nil, 0, req.URL, ferr
	}
	finalURL := req.URL
	if res.URL != "" {
		finalURL = withFragment(res.URL, req.URL)
	}
	ct, cd := fetch.ContentType(res.Header), res.Header.Get("Content-Disposition")
	if in.IsFile() {
		return nil, w.transferred(ctx, in, res, req, from, finalURL, "", start), 0, finalURL, nil
	}
	if whole && isDownloadResponse(ct, cd, res.Body) {
		a := content.WindowAsk{URL: finalURL, From: from}
		a.From.Frame = ""
		return nil, w.saved(ctx, a, finalURL, res, start), len(res.Body), finalURL, nil
	}
	if res.StatusCode == http.StatusNoContent || res.StatusCode == http.StatusResetContent {
		return nil, nil, 0, finalURL, errStays
	}
	opt.Referrer = req.Referrer
	opt.Good = ferr == nil && cmp.Or(req.Method, http.MethodGet) == http.MethodGet && cmp.Or(res.StatusCode, http.StatusOK) == http.StatusOK
	opt.Answer = res
	markup, size := "", len(res.Body)
	if whole {
		markup = opt.ShowAnswer(res.Header, finalURL, res.Body)
	} else { // the rest of it comes while the page is shown
		opt.Header, opt.Incoming = res.Header, in
	}
	p, err := content.LoadHTMLWithOptions(ctx, finalURL, markup, opt)
	if !whole {
		dur, size, ferr = in.Ended()
	}
	if p != nil {
		e := content.NetworkEntry{Kind: "document", Method: req.Method, URL: finalURL, Status: res.StatusCode, DurationMS: dur.Milliseconds(), Bytes: size, Referer: req.Referrer}
		if e.Status == 0 {
			e.Status = http.StatusOK
		}
		if ferr != nil {
			e.Error = ferr.Error()
		}
		p.PrependNetwork(e)
	}
	return p, nil, size, finalURL, err
}

// fileType is a file's media type by its name; "" is for its bytes to tell.
func fileType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm", ".shtml", ".shtm":
		return "text/html"
	case ".xhtml", ".xht":
		return "application/xhtml+xml"
	case ".svg":
		return "image/svg+xml"
	case ".json":
		return "application/json"
	case ".js", ".mjs":
		return "text/javascript"
	case ".css":
		return "text/css"
	case ".xml":
		return "text/xml"
	case ".txt", ".text", ".md", ".markdown", ".go", ".log":
		return "text/plain"
	}
	return ""
}
