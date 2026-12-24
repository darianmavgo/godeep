package fetch

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// blobs are the pages' blob: addresses, which URL.createObjectURL hands out,
// for whatever loads one: an image, a script, a style sheet, a frame.
type blobs struct {
	mu sync.Mutex
	m  map[string]blob
	// gone are those that were dropped a moment ago: what began before that may
	// still ask for them.
	gone map[string]blob
}

// blobRest is how long a blob stays for what has begun to load.
const blobRest = 10 * time.Second

type blob struct {
	kind string
	data []byte
	gone time.Time
}

// PutBlob has address, a blob: URL, stand for data of that type until
// DropBlob. data isn't copied, and must not change.
func (f *Fetcher) PutBlob(address, kind string, data []byte) {
	f.blobs.mu.Lock()
	defer f.blobs.mu.Unlock()
	if f.blobs.m == nil {
		f.blobs.m = map[string]blob{}
	}
	f.blobs.m[address] = blob{kind: kind, data: data}
}

// DropBlob forgets address. What has begun to load goes on.
func (f *Fetcher) DropBlob(address string) {
	f.blobs.mu.Lock()
	defer f.blobs.mu.Unlock()
	b, ok := f.blobs.m[address]
	delete(f.blobs.m, address)
	now := time.Now()
	for k, old := range f.blobs.gone {
		if now.Sub(old.gone) > blobRest {
			delete(f.blobs.gone, k)
		}
	}
	if ok && len(b.data) < 4<<20 {
		if f.blobs.gone == nil {
			f.blobs.gone = map[string]blob{}
		}
		b.gone = now
		f.blobs.gone[address] = b
	}
}

// HasBlob reports whether address, which may have a fragment, is a blob: URL that
// stands for something now.
func (f *Fetcher) HasBlob(address string) bool {
	address, _, _ = strings.Cut(strings.TrimSpace(address), "#")
	f.blobs.mu.Lock()
	defer f.blobs.mu.Unlock()
	_, ok := f.blobs.m[address]
	return ok
}

// blob answers a request for a blob: address, which only pages of the origin
// that made it may load.
func (f *Fetcher) blob(ctx context.Context, r Request, method string, u *url.URL) (*Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	at := *u
	at.Fragment, at.RawFragment = "", ""
	address := at.String()
	f.blobs.mu.Lock()
	b, ok := f.blobs.m[address]
	if !ok && !r.Begun.IsZero() {
		b, ok = f.blobs.gone[address]
		ok = ok && !r.Begun.After(b.gone)
	}
	f.blobs.mu.Unlock()
	if !ok || r.InitiatorOrigin != "" && r.InitiatorOrigin != Origin(u) {
		return nil, fmt.Errorf("fetch: no such blob: %s", address)
	}
	if method != http.MethodGet {
		return nil, fmt.Errorf("fetch: method %s not supported for blob:", method)
	}
	res := &Response{URL: address, StatusCode: http.StatusOK, StatusText: "OK", Header: http.Header{}, Body: b.data, Type: "basic"}
	if span := r.Header.Get("Range"); span != "" {
		from, to, ok := blobSpan(span, len(b.data))
		if !ok {
			return nil, fmt.Errorf("fetch: range %q of a blob of %d bytes", span, len(b.data))
		}
		res.StatusCode, res.StatusText = http.StatusPartialContent, "Partial Content"
		res.Body = b.data[from:to:to]
		res.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to-1, len(b.data)))
	}
	res.Header.Set("Content-Length", strconv.Itoa(len(res.Body)))
	res.Header.Set("Content-Type", b.kind)
	return res, nil
}

// blobSpan reads a Range header for size bytes: from, and to after the last.
func blobSpan(span string, size int) (from, to int, ok bool) {
	rest, ok := strings.CutPrefix(span, "bytes=")
	first, last, ok2 := strings.Cut(rest, "-")
	if !ok || !ok2 {
		return 0, 0, false
	}
	if first == "" { // the last so many
		n, err := strconv.Atoi(last)
		return max(0, size-n), size, err == nil && n > 0 && size > 0
	}
	from, err := strconv.Atoi(first)
	if err != nil || from < 0 || from >= size {
		return 0, 0, false
	}
	if last == "" {
		return from, size, true
	}
	to, err = strconv.Atoi(last)
	if err != nil || to < from {
		return 0, 0, false
	}
	return from, min(to, size-1) + 1, true
}
