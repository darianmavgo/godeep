package content

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/text/transform"

	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/js"
)

// wholeFor is how long the rest of a document may take, once it begins to come,
// for the page to be made of all of it at once.
const wholeFor = 20 * time.Millisecond

// Incoming is an answer that is still coming in. Fetch is for one goroutine, and
// Begin and the page made of the answer for another.
type Incoming struct {
	mu     sync.Mutex
	head   *fetch.Response
	body   []byte // what has come, until the page takes it
	size   int
	most   int // bytes; 0: fetch.MaxBody
	began  time.Time
	ended  bool
	res    *fetch.Response // of the end
	err    error
	parted bool // the page is made of parts
	taken  int  // bytes that the page has
	seen   int  // of those, what it had done with when it last waited for more
	made   time.Time
	took   time.Duration

	more chan struct{} // something is new
	hold *js.Steering  // the page gets nothing while this has halted
	held func()        // has more told once it goes on

	// The document's address, and the encoding of the page around it if that is of
	// the same origin, for a frame. Set before Begin.
	url, parentCharset string

	// OnHead, if set, is called on Fetch's goroutine when the answer begins.
	OnHead func()

	// The page has these from Begin on.
	charset string
	decode  transform.Transformer // nil: it is UTF-8
	left    []byte                // the start of a character
	begun   bool                  // past the byte order mark
	stop    context.CancelFunc    // ends Fetch
	unlink  func() bool           // has Fetch go on when its context ends

	// Files has Begin give an answer that isn't to be shown at once, for Rest.
	Files bool
	file  bool // it is one
	taker chan func([]byte) error
	takes func([]byte) error
	done  <-chan struct{} // Fetch was ended
}

// NewIncoming returns an answer that has yet to come.
func NewIncoming() *Incoming {
	return &Incoming{more: make(chan struct{}, 1), taker: make(chan func([]byte) error, 1), made: time.Now()}
}

func (in *Incoming) tell() {
	select {
	case in.more <- struct{}{}:
	default:
	}
}

// Fetch gets the answer to r. It returns once all of that is there.
func (in *Incoming) Fetch(ctx context.Context, f *fetch.Fetcher, r fetch.Request) {
	in.most = f.MaxBody()
	in.fetch(ctx, r, f.Do)
}

func (in *Incoming) fetch(ctx context.Context, r fetch.Request, do func(context.Context, fetch.Request) (*fetch.Response, error)) {
	from := ctx
	ctx, stop := context.WithCancel(context.WithoutCancel(from))
	defer stop()
	unlink := context.AfterFunc(from, stop)
	defer unlink()
	in.mu.Lock()
	in.stop, in.unlink, in.done = stop, unlink, ctx.Done()
	in.mu.Unlock()
	r.OnHead, r.OnBody = in.onHead, in.onBody
	in.end(do(ctx, r))
}

func (in *Incoming) onHead(r *fetch.Response) {
	in.mu.Lock()
	in.head = r
	in.mu.Unlock()
	if in.OnHead != nil {
		in.OnHead()
	}
	in.tell()
}

func (in *Incoming) onBody(b []byte) error {
	in.mu.Lock()
	if in.file {
		in.size += len(b)
		in.mu.Unlock()
		return in.pass(b)
	}
	defer in.mu.Unlock()
	if in.size == 0 {
		in.began = time.Now()
	}
	if in.size += len(b); in.size > cmp.Or(in.most, fetch.MaxBody) {
		return errors.New("content: the document is too long")
	}
	in.body = append(in.body, b...)
	in.tell()
	return nil
}

// IsFile reports whether Begin gave an answer that is for Rest.
func (in *Incoming) IsFile() bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.file
}

// pass gives b to who takes the file, and waits for them.
func (in *Incoming) pass(b []byte) error {
	if in.takes == nil {
		select {
		case in.takes = <-in.taker:
		case <-in.done:
			return context.Canceled
		}
	}
	return in.takes(b)
}

// Rest gives take the parts of an answer that Begin said isn't to be shown, all of
// them, and returns when that has ended. It goes on when the context of Fetch ends;
// ctx ends it. take is called on one goroutine at a time, and may wait.
func (in *Incoming) Rest(ctx context.Context, take func([]byte) error) error {
	in.mu.Lock()
	if in.unlink != nil {
		in.unlink()
	}
	start, stop := in.body, in.stop
	in.body = nil
	in.mu.Unlock()
	defer context.AfterFunc(ctx, stop)()
	if err := take(start); err != nil {
		stop()
		return err
	}
	in.taker <- take
	for {
		in.mu.Lock()
		ended, err := in.ended, in.err
		in.mu.Unlock()
		if ended {
			return cmp.Or(ctx.Err(), err)
		}
		<-in.more
	}
}

func (in *Incoming) end(res *fetch.Response, err error) {
	in.mu.Lock()
	if res != nil && in.head != nil && !in.parted && !in.file {
		whole := *res
		whole.Body = in.body
		res = &whole
	}
	in.res, in.err, in.ended, in.took = res, err, true, time.Since(in.made)
	in.mu.Unlock()
	in.tell()
}

// Stop ends Fetch: nothing needs the rest.
func (in *Incoming) Stop() {
	in.mu.Lock()
	stop := in.stop
	in.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// Begin waits for the answer. It returns all of it, or if it is a document that
// goes on coming, whole is false and res is its head: Options.Incoming makes a page
// of that. shown is asked whether such an answer is one to show. With Files, one
// that isn't is given by Rest, and whole is false too.
func (in *Incoming) Begin(ctx context.Context, shown func(head *fetch.Response, start []byte) bool) (res *fetch.Response, whole bool, err error) {
	for {
		in.mu.Lock()
		var wait <-chan time.Time
		switch {
		case in.ended:
			defer in.mu.Unlock()
			return in.res, true, in.err
		case in.head == nil || in.size == 0:
		case in.playable() && shown(in.head, in.body):
			// Its document loads it, as much as it needs of it.
			defer in.mu.Unlock()
			in.stop()
			res := *in.head
			res.Body = bytes.Clone(in.body)
			return &res, true, nil
		default:
			if left := time.Until(in.began.Add(wholeFor)); left > 0 && !(in.Files && in.size > 1<<20) {
				wait = time.After(left)
				break
			}
			ct := fetch.ContentType(in.head.Header)
			if in.Files && !shown(in.head, in.body) {
				in.file = true
				defer in.mu.Unlock()
				return in.head, false, nil
			}
			if documentType(ct, in.body) != "text/html" || !shown(in.head, in.body) || !in.knowCharset(ct) {
				break // it takes all of it
			}
			in.parted = true
			defer in.mu.Unlock()
			return in.head, false, nil
		}
		in.mu.Unlock()
		select {
		case <-in.more:
		case <-wait:
		case <-ctx.Done():
			return nil, true, ctx.Err()
		}
	}
}

// playable reports whether the answer is a film or a sound.
func (in *Incoming) playable() bool {
	return isMediaDocument(documentType(fetch.ContentType(in.head.Header), in.body))
}

// knowCharset finds the encoding of the document, if there is enough of it to
// tell.
func (in *Incoming) knowCharset(contentType string) bool {
	low := bytes.ToLower(in.body[:min(len(in.body), 1<<16)])
	if len(in.body) < 3 || marked(in.body) == "" && charsetOf(contentType) == "" && metaCharset(in.body) == "" &&
		len(low) < 1<<16 && !bytes.Contains(low, []byte("<body")) && !bytes.Contains(low, []byte("</head")) {
		return false
	}
	in.charset = documentCharset(contentType, in.url, in.body, in.parentCharset)
	if in.charset != "" && in.charset != "UTF-8" {
		if enc, _ := lookup(in.charset); enc != nil {
			in.decode = enc.NewDecoder()
		}
	}
	return true
}

// facts are what is known of the answer so far: its head, when it had ended (zero:
// not yet), and its length.
func (in *Incoming) facts() (head *fetch.Response, ended time.Time, size int) {
	in.mu.Lock()
	defer in.mu.Unlock()
	head, size = in.head, in.size
	if in.res != nil {
		head, size = in.res, max(size, len(in.res.Body))
	}
	if in.ended {
		ended = in.made.Add(in.took)
	}
	return head, ended, size
}

// Ended tells of the end of an answer whose page came in parts: how long it took
// and how much there was. The page may have been stopped before.
func (in *Incoming) Ended() (took time.Duration, size int, err error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if !in.ended {
		return time.Since(in.made), in.size, context.Canceled
	}
	return in.took, in.size, in.err
}

// take returns the text that has come since the last time, and whether it is the
// last.
func (in *Incoming) take() (text string, last bool) {
	in.mu.Lock()
	if in.hold.Halted() {
		in.mu.Unlock()
		in.held()
		return "", false
	}
	b, last := in.body, in.ended
	in.body, in.taken = nil, in.size
	in.mu.Unlock()
	if len(in.left) > 0 {
		b = append(in.left, b...)
		in.left = nil
	}
	if in.decode == nil {
		if n := unfinished(b); n > 0 && !last {
			in.left = bytes.Clone(b[len(b)-n:])
			b = b[:len(b)-n]
		}
		text = string(b)
	} else {
		text, in.left = decodePart(in.decode, b, last)
	}
	if !in.begun && text != "" {
		in.begun = true
		text = string(bytes.TrimPrefix([]byte(text), []byte("\uFEFF")))
	}
	return text, last
}

// rest notes that the page waits for more, and for nothing else.
func (in *Incoming) rest() {
	in.mu.Lock()
	in.seen = in.taken
	in.mu.Unlock()
}

// unfinished is how many bytes at the end of b are the start of a character of
// UTF-8.
func unfinished(b []byte) int {
	for n := 1; n < utf8.UTFMax && n <= len(b); n++ {
		if c := b[len(b)-n]; utf8.RuneStart(c) {
			if c >= utf8.RuneSelf && !utf8.FullRune(b[len(b)-n:]) {
				return n
			}
			return 0
		}
	}
	return 0
}

// decodePart decodes b, and returns what of it needs what follows.
func decodePart(t transform.Transformer, b []byte, last bool) (text string, left []byte) {
	var out []byte
	buf := make([]byte, 4<<10)
	for {
		n, used, err := t.Transform(buf, b, last)
		out = append(out, buf[:n]...)
		b = b[used:]
		if err != transform.ErrShortDst {
			return string(out), bytes.Clone(b)
		}
	}
}
