package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"strings"
	"time"

	"godeep/kernel/vfs"
)

// testFiles changes files on GODEEPDATA at random, in a directory of its
// own, and after each change compares what ReadAt gives with what was
// written, and now and then with the file opened afresh: fs/fat remembers
// where files are for ReadAt and WriteAt, opening goes by the disk. From
// Omarchy, fsck.vfat -n on the unmounted volume checks the rest.
func testFiles(ctx context.Context, env Env) error {
	if env.FS == nil {
		return skipf("no filesystem")
	}
	vol, err := waitGodeepData(ctx, env, 10*time.Second)
	if err != nil {
		return skipf("no GODEEPDATA volume: %v", err)
	}
	w, ok := vol.(vfs.Writable)
	if !ok || !vfs.IsWritable(vol) || vol.Type() == "memfs" {
		return skipf("GODEEPDATA is %s here, not a disk that can be written", vol.Type())
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	const dir = "selftest-files"
	names := []string{dir + "/a.bin", dir + "/A long name with spaces.data", dir + "/c"}
	clean := func() error {
		for _, n := range append(names, dir) {
			if err := w.Remove(n); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		return nil
	}
	if err := clean(); err != nil {
		return err
	}
	if err := w.Mkdir(dir); err != nil {
		return err
	}
	const seed, steps, biggest = 20261217, 1500, 300_000
	r := rand.New(rand.NewPCG(seed, 1))
	want := map[string][]byte{} // what each file must hold
	some := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(r.Uint32())
		}
		return b
	}
	fresh := func(name string) error {
		f, err := vol.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		got, err := io.ReadAll(f)
		if err == nil && !bytes.Equal(got, want[name]) {
			err = fmt.Errorf("%s: opened afresh it has %d bytes, not the %d written", name, len(got), len(want[name]))
		}
		return err
	}
	counts := map[string]int{}
	step := func() (what string, err error) {
		name := names[r.IntN(len(names))]
		has, there := want[name]
		called := name
		if r.IntN(4) == 0 {
			called = strings.ToUpper(name) // the same file on FAT
		}
		what = "write"
		switch k := r.IntN(20); {
		case !there:
			what = "create"
			b := some(r.IntN(40_000))
			err = w.WriteFile(name, b)
			want[name] = b
		case k == 0:
			what = "remove"
			err = w.Remove(called)
			delete(want, name)
			if err == nil {
				if _, rerr := w.ReadAt(name, make([]byte, 1), 0); !errors.Is(rerr, fs.ErrNotExist) {
					err = fmt.Errorf("it can still be read: %v", rerr)
				}
			}
			return what, err
		case k == 1:
			what = "replace"
			b := some(r.IntN(40_000))
			err = w.WriteFile(called, b)
			want[name] = b
		case k <= 3:
			what = "truncate"
			n := r.IntN(biggest)
			err = w.Truncate(called, int64(n))
			if n <= len(has) {
				want[name] = has[:n:n]
			} else {
				want[name] = append(has[:len(has):len(has)], make([]byte, n-len(has))...)
			}
		case k == 4:
			what = "rename"
			to := names[r.IntN(len(names))]
			if to == name {
				return what, nil
			}
			err = w.Rename(name, to)
			want[to] = has
			delete(want, name)
			name, called = to, to
		default: // as SQLite does: pages, at the end too
			b := some(1 + r.IntN(9000))
			if r.IntN(30) == 0 { // over many clusters: these go to the disk in one piece
				b = some(150_000 + r.IntN(1_000_000))
			}
			off := r.IntN(min(len(has)+1, biggest))
			_, err = w.WriteAt(called, b, int64(off))
			now := bytes.Clone(has)
			if need := off + len(b); need > len(now) {
				now = append(now, make([]byte, need-len(now))...)
			}
			copy(now[off:], b)
			want[name] = now
		}
		if err != nil {
			return what, err
		}
		all := want[name]
		if len(all) > 0 {
			off := r.IntN(len(all))
			b := make([]byte, min(len(all)-off, 1+r.IntN(20_000)))
			if n, err := w.ReadAt(called, b, int64(off)); err != nil && err != io.EOF || !bytes.Equal(b[:n], all[off:off+len(b)]) {
				return what, fmt.Errorf("%s: %d bytes at %d read back wrong (%d, %v)", name, len(b), off, n, err)
			}
		}
		if r.IntN(10) == 0 {
			return what, fresh(name)
		}
		return what, nil
	}
	t0 := time.Now()
	for i := range steps {
		what, err := step()
		if err == nil {
			err = ctx.Err()
		}
		if err != nil { // the files stay, to be looked at
			return fmt.Errorf("step %d (seed %d), %s: %w", i, seed, what, err)
		}
		counts[what]++
	}
	took := time.Since(t0)
	for name := range want {
		if err := fresh(name); err != nil {
			return fmt.Errorf("at the end: %w", err)
		}
	}
	big, err := bigFile(w, names[0], some)
	if err != nil {
		return err
	}
	if err := clean(); err != nil {
		return err
	}

	// A page at the end of the largest file there is.
	page, speed := make([]byte, 4096), "no database"
	if fi, err := fs.Stat(vol, "godeep/godeep.db"); err == nil && fi.Size() > 8192 {
		t0 := time.Now()
		const reads = 200
		for i := range reads {
			if _, err := w.ReadAt("godeep/godeep.db", page, fi.Size()-int64(1+i%2)*4096); err != nil && err != io.EOF {
				return err
			}
		}
		speed = fmt.Sprintf("a page at the end of godeep.db (%d MB) in %v", fi.Size()>>20, time.Since(t0)/reads)
	}
	return passed{fmt.Sprintf("%s: %d random changes in %v %v, all read back right; %s; %s", vol.Type(), steps, took.Round(time.Millisecond), counts, big, speed)}
}

// bigFile writes a file of 64 MB as a build writes its results, reads it back
// and says how fast both went.
func bigFile(w vfs.Writable, name string, some func(int) []byte) (string, error) {
	const size = 64 << 20
	b := bytes.Repeat(some(1<<20+7), size>>20)[:size]
	t0 := time.Now()
	if err := w.WriteFile(name, b); err != nil {
		return "", err
	}
	wrote := time.Since(t0)
	got := make([]byte, size)
	t0 = time.Now()
	if n, err := w.ReadAt(name, got, 0); err != nil && err != io.EOF || !bytes.Equal(got[:n], b) {
		return "", fmt.Errorf("%s: a file of %d bytes read back wrong (%d, %v)", name, size, n, err)
	}
	read := time.Since(t0)
	rate := func(d time.Duration) float64 { return size / 1e6 / d.Seconds() }
	return fmt.Sprintf("64 MB written at %.0f MB/s, read at %.0f MB/s", rate(wrote), rate(read)), nil
}
