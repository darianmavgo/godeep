package fetch

import (
	"io"
	"net/http"
	"strings"
	"time"
)

// head is resp, the last answer of a request, without its body.
func (f *Fetcher) head(meta reqMeta, resp *http.Response) *Response {
	u := resp.Request.URL
	if hstsHdr := resp.Header.Get("Strict-Transport-Security"); hstsHdr != "" {
		now := time.Now()
		if f.Now != nil {
			now = f.Now()
		}
		f.hsts().Observe(u, hstsHdr, now)
	}
	res := &Response{
		URL:        u.String(),
		StatusCode: resp.StatusCode,
		Header:     resp.Header.Clone(),
		Protocol:   normalizeHTTPProto(resp.Proto),
		WireBytes:  int(max(resp.ContentLength, 0)),
		local:      f.hosts.spaceOf(u.Hostname()),
		TLS:        resp.TLS,
	}
	for q := resp.Request; q != nil && q.Response != nil && q.Response.Request != nil; q = q.Response.Request {
		res.Redirects++
		res.Crossed = res.Crossed || Origin(q.URL) != Origin(q.Response.Request.URL)
	}
	if resp.ProtoMajor == 1 {
		_, res.StatusText, _ = strings.Cut(resp.Status, " ")
	}
	if c := meta.held; c != nil {
		res.altered, res.given, res.kept = c.altered, c.given, c.used && !c.altered
	}
	if meta.crossing != nil {
		res.Type, res.Leads = meta.crossing.kind(), meta.crossing.leads
	}
	return res
}

// stream gives resp to r.OnHead and r.OnBody.
func (f *Fetcher) stream(r Request, meta reqMeta, resp *http.Response) (*Response, error) {
	res := f.head(meta, resp)
	told := *res
	r.OnHead(&told)
	size := 0
	if resp.Body != nil {
		buf := make([]byte, 64<<10)
		if n := resp.ContentLength; n > 0 && n <= min(r.keep, 8<<20) { // a server may say anything
			res.Body = make([]byte, 0, n)
		}
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				size += n
				if int64(size) <= r.keep {
					res.Body = append(res.Body, buf[:n]...)
				} else {
					res.Body, res.partial = nil, true
				}
				if err := r.OnBody(buf[:n]); err != nil {
					return nil, err
				}
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
		}
	}
	if resp.ContentLength <= 0 {
		res.WireBytes = size
	}
	if resp.StatusCode >= 400 {
		return res, &StatusError{URL: res.URL, Status: resp.StatusCode}
	}
	return res, nil
}
