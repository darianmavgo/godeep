package fetch

import (
	"context"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/debuglog"
)

// SetDebug has f and its cookies log to l what they do. Call it before the
// first request. Nil: nothing is logged.
func (f *Fetcher) SetDebug(l *debuglog.Log) {
	f.debug = l
	f.Cookies.SetDebug(l)
}

// Debug is the log of SetDebug, or nil.
func (f *Fetcher) Debug() *debuglog.Log {
	if f == nil {
		return nil
	}
	return f.debug
}

func (f *Fetcher) logRequest(r *http.Request) {
	watchedOf(r.Context()).goes(r)
	if f.debug.On() {
		facts := []string{"for", r.Header.Get("Sec-Fetch-Dest")}
		for i, s := range debuglog.Sent(r.URL, r.Header) {
			if i%2 == 0 {
				s = "header " + s
			}
			facts = append(facts, s)
		}
		facts = append(facts, f.debug.Secret("address", r.URL.String())...)
		for _, name := range slices.Sorted(maps.Keys(r.Header)) {
			facts = append(facts, f.debug.Secret("header "+strings.ToLower(name), strings.Join(r.Header[name], ", "))...)
		}
		f.debug.Add(debuglog.Request, r.Method+" "+debuglog.Address(r.URL), facts...)
	}
}

func (f *Fetcher) logResponse(r *http.Request, resp *http.Response, err error) {
	watchedOf(r.Context()).answered(r, resp, "")
	if !f.debug.On() {
		return
	}
	facts := f.debug.Secret("address", r.URL.String())
	if resp != nil {
		for _, name := range slices.Sorted(maps.Keys(resp.Header)) {
			facts = append(facts, f.debug.Secret("answered "+strings.ToLower(name), strings.Join(resp.Header[name], ", "))...)
		}
		facts = append(facts, "status", strconv.Itoa(resp.StatusCode), "protocol", normalizeHTTPProto(resp.Proto))
		if to, lerr := resp.Location(); lerr == nil {
			facts = append(facts, "to", debuglog.Address(to))
			facts = append(facts, f.debug.Secret("to", to.String())...)
		}
	}
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		facts = append(facts, "error", debuglog.Text(r.URL.String(), err.Error()))
	}
	f.debug.Add(debuglog.Response, r.Method+" "+debuglog.Address(r.URL), facts...)
}

func (f *Fetcher) logKept(ctx context.Context, u *url.URL, where string) {
	watchedOf(ctx).keeps(where)
	if f.debug.On() {
		f.debug.Add(debuglog.Cache, debuglog.Address(u), "kept", where)
	}
}

func (f *Fetcher) logDials(dial dialFunc) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if f.debug.On() {
			why := ""
			if err != nil {
				why = err.Error()
			}
			f.debug.Add(debuglog.Connection, addr, "error", why)
		}
		return c, err
	}
}

// logMoved is logKept for resp, a redirect of r that is kept.
func (f *Fetcher) logMoved(r *http.Request, resp *http.Response, where string) {
	if f.debug.On() {
		f.debug.Add(debuglog.Cache, debuglog.Address(r.URL), "kept", where)
	}
	t := watchedOf(r.Context())
	t.goes(r)
	t.answered(r, resp, "memory")
}
