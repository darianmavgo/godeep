package content

import (
	"crypto/rand"
	"fmt"
	"slices"
	"sync"
	"time"
)

// What the developer tools have to do with the files that a profile's tabs save
// (content/browser/devtools/protocol/devtools_download_manager_delegate.cc): their
// clients hear of each, and can say where all go.

// Download is how far a file is. Its tab and frame are those that led to it.
type Download struct {
	ID         string
	Tab, Frame string
	URL, Name  string
	Got, Total int64  // Total 0: nobody knows
	State      string // "inProgress", "completed" or "canceled"
	Path       string // where it is, once completed
	Begins     bool   // the first that is told of it
}

// DownloadWay is where files go: as the person has it with How "", or with "deny" nowhere,
// with "allow" to Folder, and with "allowAndName" there by their IDs.
type DownloadWay struct{ How, Folder string }

// Downloads are a profile's. Any goroutine may use them.
type Downloads struct {
	mu    sync.Mutex
	hear  []*func(Download)
	way   DownloadWay
	turn  int
	known map[string]func() // what cancels one, also of those that are over
}

// Downloads are those of the bus's profile.
func (b *BroadcastBus) Downloads() *Downloads { return &b.downloads }

// Hear has fn told of each step, one after the other, until stop is called.
func (d *Downloads) Hear(fn func(Download)) (stop func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hear = append(d.hear, &fn)
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.hear = slices.DeleteFunc(slices.Clone(d.hear), func(o *func(Download)) bool { return o == &fn })
	}
}

// Send has files go another way until back is called, or somebody else says something.
func (d *Downloads) Send(way DownloadWay) (back func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.turn++
	d.way = way
	turn := d.turn
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.turn == turn {
			d.way = DownloadWay{}
		}
	}
}

// Way is where files go now.
func (d *Downloads) Way() DownloadWay {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.way
}

// Cancel ends the one with an ID, if it isn't over. It reports whether there was one.
func (d *Downloads) Cancel(id string) bool {
	d.mu.Lock()
	cancel := d.known[id]
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return cancel != nil
}

// DownloadTold tells of one file.
type DownloadTold struct {
	d    *Downloads
	mu   sync.Mutex
	now  Download
	last time.Time
	over bool
}

// Begin tells of a file that comes, and gives it its ID. cancel ends it.
func (d *Downloads) Begin(one Download, cancel func()) *DownloadTold {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	one.ID = fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
	one.State, one.Begins = "inProgress", true
	d.mu.Lock()
	if d.known == nil {
		d.known = map[string]func(){}
	}
	d.known[one.ID] = cancel
	d.mu.Unlock()
	t := &DownloadTold{d: d, now: one}
	d.tell(one)
	t.now.Begins = false
	d.tell(t.now)
	t.last = time.Now()
	return t
}

func (d *Downloads) tell(one Download) {
	d.mu.Lock()
	hear := d.hear
	d.mu.Unlock()
	for _, fn := range hear {
		(*fn)(one)
	}
}

// ID is its name.
func (t *DownloadTold) ID() string { return t.now.ID }

// Got says how much there is of it. That is told twice a second, as in Chromium
// (kUpdatePeriodMs).
func (t *DownloadTold) Got(n int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.now.Got = n; t.over || time.Since(t.last) < 500*time.Millisecond {
		return
	}
	t.last = time.Now()
	t.d.tell(t.now)
}

// Ends says that it is at path, or with "" that there is none.
func (t *DownloadTold) Ends(path string, size int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over {
		return
	}
	t.over, t.now.State, t.now.Got = true, "canceled", size
	if path != "" {
		t.now.State, t.now.Path = "completed", path
	}
	t.d.tell(t.now)
	t.d.mu.Lock()
	defer t.d.mu.Unlock()
	t.d.known[t.now.ID] = func() {}
}
