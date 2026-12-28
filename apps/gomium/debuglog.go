package gomium

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"time"

	"github.com/darianmavgo/gomium/web/debuglog"
	"github.com/darianmavgo/gomium/web/fetch"
)

// mostDebug is how long a debug log may get.
const mostDebug = 64 << 20

// DebugFile is a debug log (pkg/web/debuglog) on its way to a file that can
// only be written whole.
type DebugFile struct {
	path  string
	write func(path string, data []byte) error

	mu    sync.Mutex
	buf   bytes.Buffer
	saved int

	once sync.Once
	quit chan struct{}
	done chan struct{}
}

// DebugTo has f, which has its mode and no request yet, log to the file path.
// Nothing is written before Save, Keep or Close. With secrets it has values of
// cookies and storage and whole addresses too.
func DebugTo(f *fetch.Fetcher, path string, secrets bool, write func(path string, data []byte) error) *DebugFile {
	d := &DebugFile{path: path, write: write, quit: make(chan struct{})}
	l := debuglog.New(d, "Gomium as "+f.Mode().Name+" "+f.Mode().Get("browser_identity.version"))
	if secrets {
		l.WithSecrets()
	}
	f.SetDebug(l)
	return d
}

func (d *DebugFile) Write(b []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.buf.Len()+len(b) > mostDebug {
		return 0, errors.New("gomium: the debug log is full")
	}
	return d.buf.Write(b)
}

// Save writes what there is.
func (d *DebugFile) Save() error {
	d.mu.Lock()
	n := d.buf.Len()
	if n == d.saved {
		d.mu.Unlock()
		return nil
	}
	data := bytes.Clone(d.buf.Bytes())
	d.mu.Unlock()
	if err := d.write(d.path, data); err != nil {
		return err
	}
	d.mu.Lock()
	d.saved = n
	d.mu.Unlock()
	return nil
}

// Keep saves the log every few seconds until Close, on the goroutine start makes.
func (d *DebugFile) Keep(start func(name string, fn func())) {
	d.done = make(chan struct{})
	start("gomium-debug-log", func() {
		defer close(d.done)
		for {
			select {
			case <-time.After(3 * time.Second):
				_ = d.Save() // Close tries again, and tells
			case <-d.quit:
				return
			}
		}
	})
}

// Close writes the rest.
func (d *DebugFile) Close(ctx context.Context) error {
	d.once.Do(func() { close(d.quit) })
	if d.done != nil {
		select {
		case <-d.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return d.Save()
}
