package gomiumgio

import (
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
	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// loadTarget loads target for a tab: a built-in page, or an answer of the web
// or a file, which is shown (HTML, text, pictures) or else saved.
func (w *Tab) loadTarget(ctx, load context.Context, target string, view viewSize, fallbackBM []settings.WebBookmark, fallbackHist []settings.WebHistoryEntry, seq int, push bool) (page *content.Page, dl *downloadResult, rawSize int, finalTarget string, err error) {
	f := w.webFetcher(ctx)
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		trimmed = HomeURL
	}
	if trimmed == "about:blank" {
		p, err := content.LoadHTMLWithOptions(ctx, trimmed, "<!doctype html>"+w.seat.Written(), w.pageOptions(ctx, load, view, f, w.onLive(ctx, seq, "", push)))
		return p, nil, 0, trimmed, err
	}
	if isBuiltInURL(trimmed) {
		p, n, err := loadBuiltInPage(ctx, trimmed, view.w, view.h, f, w.opt.Store, fallbackBM, fallbackHist, w.pal.light, w.poke, w.spawnFor(ctx, "gomium-subresource"), w.seat)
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
	norm := normalizeAddressBarTarget(trimmed, existsLocal)

	if strings.HasPrefix(norm, "http://") || strings.HasPrefix(norm, "https://") {
		start := time.Now()
		in := content.NewIncoming()
		w.spawnFor(ctx, "gomium-document")(func(context.Context) {
			in.Fetch(load, f, fetch.Request{Method: http.MethodGet, URL: norm})
		})
		res, whole, ferr := in.Begin(load, func(head *fetch.Response, start []byte) bool {
			return !isDownloadResponse(head.Header.Get("Content-Type"), head.Header.Get("Content-Disposition"), start)
		})
		dur := time.Since(start)
		if ctx.Err() == nil {
			w.answered.Store(true)
		}
		var se *fetch.StatusError
		if ferr != nil && !(errors.As(ferr, &se) && res != nil && len(res.Body) > 0) {
			return nil, nil, 0, norm, ferr
		}
		finalURL := norm
		if res.URL != "" {
			finalURL = withFragment(res.URL, norm)
		}
		ct, cd := res.Header.Get("Content-Type"), res.Header.Get("Content-Disposition")
		if whole && isDownloadResponse(ct, cd, res.Body) {
			dl := &downloadResult{filename: downloadFilename(cd, finalURL, ct), size: len(res.Body)}
			if w.opt.SaveDownload != nil {
				dl.path, dl.err = w.opt.SaveDownload(ctx, dl.filename, res.Body)
			} else {
				dl.err = errors.New("there is no place to save it")
			}
			return nil, dl, len(res.Body), finalURL, nil
		}
		opt := w.pageOptions(ctx, load, view, f, w.onLive(ctx, seq, "", push))
		if _, own := content.Markup(ct, finalURL, res.Body); !own {
			opt.Header = res.Header // else the page is Gomium's own, which shows the file
		}
		markup, size := "", len(res.Body)
		if whole {
			markup, opt.Charset = content.DocumentMarkup(ct, finalURL, res.Body)
		} else { // the rest of it comes while the page is shown
			opt.Incoming = in
		}
		p, err := content.LoadHTMLWithOptions(ctx, finalURL, markup, opt)
		if !whole {
			dur, size, ferr = in.Ended()
		}
		if p != nil {
			e := content.NetworkEntry{Kind: "document", Method: http.MethodGet, URL: finalURL, Status: res.StatusCode, DurationMS: dur.Milliseconds(), Bytes: size}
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
	if !content.Shown(ct, raw) {
		return nil, nil, 0, norm, fmt.Errorf("%s isn't a page, a picture or text", localPath)
	}
	opt := w.pageOptions(ctx, load, view, f, w.onLive(ctx, seq, norm, push))
	var markup string
	markup, opt.Charset = content.DocumentMarkup(ct, pageURL, raw)
	p, err := content.LoadHTMLWithOptions(ctx, pageURL, markup, opt)
	if p != nil {
		p.PrependNetwork(content.NetworkEntry{Kind: "document", Method: http.MethodGet, URL: pageURL, Status: http.StatusOK, Bytes: len(raw)})
	}
	return p, nil, len(raw), norm, err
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
