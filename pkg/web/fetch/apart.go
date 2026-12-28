package fetch

import (
	"context"
	"io"
	"net/http"
	"net/http/httptrace"

	"github.com/darianmavgo/gomium/web/wire"
)

// apart sends requests with a context of their own, which ends with that of
// the request. The transports hold on to a context for as long as the
// connection it opened lives, idle for up to 90 seconds or longer, and the
// one of a page's request leads to the whole page.
type apart struct {
	http.RoundTripper
	wired bool // package wire sends
}

func (t apart) RoundTrip(r *http.Request) (*http.Response, error) {
	page := r.Context()
	ctx, cancel := context.WithCancelCause(context.Background())
	stop := context.AfterFunc(page, func() { cancel(context.Cause(page)) })
	end := func() {
		stop()
		cancel(nil)
	}
	sent := ctx
	if trace := httptrace.ContextClientTrace(page); trace != nil {
		sent = httptrace.WithClientTrace(ctx, trace)
	}
	out := r.WithContext(sent)
	if meta, _ := page.Value(reqMetaKey{}).(reqMeta); t.wired && (r.Response != nil || meta.forRule()) {
		out.Header = r.Header.Clone()
		if r.Response != nil { // which led here
			out.Header.Set(wire.Redirected, "1")
		}
		if meta.forRule() {
			out.Header.Set(wire.Ahead, "1")
		}
	}
	resp, err := t.RoundTripper.RoundTrip(out)
	if err != nil {
		end()
		return resp, err
	}
	resp.Request = r
	if resp.Body == nil || resp.Body == http.NoBody {
		end()
	} else if resp.StatusCode != http.StatusSwitchingProtocols { // whose body is the connection
		resp.Body = &endingBody{resp.Body, end}
	}
	return resp, nil
}

type endingBody struct {
	io.ReadCloser
	end func()
}

func (b *endingBody) Close() error {
	err := b.ReadCloser.Close()
	b.end()
	return err
}
