package devtools

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// IO gives the client what is too long for one answer, a part at a time
// (content/browser/devtools/protocol/io_handler.cc).

func init() { Register("IO", newIO) }

// streams are what the client of a session may read, by handle.
type streams struct {
	mu   sync.Mutex
	next int
	all  map[string]*stream
}

type stream struct {
	b      []byte
	at     int
	binary bool
	// pull, if set, gives the next bytes, up to size, as they come, and none at the end.
	pull func(size int, then func([]byte, error))
	over bool // of pull
	blob bool // its last part says that it is that
}

// stream keeps b for the client, until it closes it, and returns its handle.
func (s *Session) stream(b []byte) string {
	f := &s.files
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.all == nil {
		f.all = map[string]*stream{}
	}
	f.next++
	id := strconv.Itoa(f.next)
	f.all[id] = &stream{b: b, binary: !utf8.Valid(b)}
	return id
}

// add gives the stream with a handle more bytes, which aren't text.
func (f *streams) add(id string, b []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if o := f.all[id]; o != nil {
		o.b, o.binary = append(o.b, b...), true
	}
}

// resolveBlob names a Blob of a script: the client reads it as the stream "blob:" and that.
func (s *Session) resolveBlob(c *Call) (any, error) {
	var in struct {
		ID string `json:"objectId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if s.run == nil {
		return nil, errors.New("Invalid remote object id")
	}
	w, o, err := s.run.object(in.ID)
	if err != nil {
		return nil, err
	}
	n := make([]byte, 16)
	_, _ = rand.Read(n)
	n[6], n[8] = n[6]&15|0x40, n[8]&63|0x80
	name, kind, b, ok := w.page.Runtime.Blob(o.v, fmt.Sprintf("%x-%x-%x-%x-%x", n[:4], n[4:6], n[6:8], n[8:10], n[10:]))
	if !ok {
		return nil, errors.New("Object id doesn't reference a Blob")
	}
	binary := true
	for _, text := range []string{"text/", "application/x-javascript", "application/json", "application/xml"} {
		if strings.HasPrefix(kind, text) {
			binary = false
		}
	}
	f := &s.files
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.all == nil {
		f.all = map[string]*stream{}
	}
	if f.all["blob:"+name] == nil {
		f.all["blob:"+name] = &stream{b: b, binary: binary, blob: true}
	}
	return map[string]string{"uuid": name}, nil
}

// flow is stream for bytes that are still coming.
func (s *Session) flow(pull func(int, func([]byte, error))) string {
	id := s.stream(nil)
	s.files.mu.Lock()
	defer s.files.mu.Unlock()
	if f := s.files.all[id]; f != nil {
		f.pull = pull
	}
	return id
}

func newIO(s *Session) Part {
	f := &s.files
	return Part{
		Commands: Commands{"read": f.read, "close": f.close, "resolveBlob": s.resolveBlob},
		Close: func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.all = nil
		},
	}
}

func (f *streams) read(c *Call) (any, error) {
	in := struct {
		Handle string `json:"handle"`
		Offset *int   `json:"offset"`
		Size   int    `json:"size"`
	}{Size: 10 << 20}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.all[in.Handle]
	if s == nil {
		return nil, invalid("Invalid stream handle")
	}
	if in.Offset != nil && s.pull != nil {
		return nil, invalid("Read offset is specificed for a stream that does not support random access")
	}
	if in.Size <= 0 {
		return nil, invalid("Invalid max read size")
	}
	if s.pull != nil {
		if s.over {
			return map[string]any{"base64Encoded": false, "data": "", "eof": true}, nil
		}
		answer := c.Later()
		f.mu.Unlock() // the answer may come at once
		defer f.mu.Lock()
		s.pull(in.Size, func(b []byte, err error) {
			if err != nil {
				answer(nil, &Error{Code: serverError, Message: "Read failed"})
				return
			}
			if len(b) == 0 {
				f.mu.Lock()
				s.over = true
				f.mu.Unlock()
			}
			out := map[string]any{"base64Encoded": false, "data": string(b), "eof": len(b) == 0}
			if !utf8.Valid(b) {
				out["base64Encoded"], out["data"] = true, base64.StdEncoding.EncodeToString(b)
			}
			answer(out, nil)
		})
		return nil, nil
	}
	if in.Offset != nil {
		s.at = max(0, min(*in.Offset, len(s.b)))
	}
	part := s.b[s.at:min(s.at+in.Size, len(s.b))]
	if !s.binary { // a letter is not cut in two
		for cut := 0; cut < utf8.UTFMax && len(part) > cut+1 && s.at+len(part) < len(s.b); cut++ {
			if utf8.Valid(part[:len(part)-cut]) {
				part = part[:len(part)-cut]
				break
			}
		}
	}
	s.at += len(part)
	out := map[string]any{"base64Encoded": s.binary, "data": string(part), "eof": len(part) == 0 || s.blob && s.at == len(s.b)}
	if s.binary {
		out["data"] = base64.StdEncoding.EncodeToString(part)
	}
	return out, nil
}

func (f *streams) close(c *Call) (any, error) {
	var in struct {
		Handle string `json:"handle"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.all[in.Handle] == nil {
		return nil, invalid("Invalid stream handle")
	}
	delete(f.all, in.Handle)
	return nil, nil
}
