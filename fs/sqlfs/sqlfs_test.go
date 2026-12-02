package sqlfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"sync"
	"testing"
	"testing/fstest"

	"godeep/kernel/block"
	"godeep/pkg/sqlraw"
)

const diskBytes = 64 << 20

func newDisk() *block.Mem { return block.NewMem(4096, diskBytes/4096) }

func format(t *testing.T, d block.Writer) *FS {
	t.Helper()
	f, err := Format(context.Background(), d, "TEST")
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func mount(t *testing.T, d block.Device) *FS {
	t.Helper()
	f, err := Mount(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func pattern(n int, seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, 1))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

func TestFilesAndDirs(t *testing.T) {
	f := format(t, newDisk())
	defer f.Close()
	must(t, f.Mkdir("docs"))
	must(t, f.Mkdir("docs/deep"))
	must(t, f.WriteFile("docs/a.txt", []byte("hello")))
	big := pattern(3*ChunkSize+1234, 1) // several chunks, the last partial
	must(t, f.WriteFile("docs/deep/big.bin", big))
	must(t, f.WriteFile("top", nil))

	if b, err := f.ReadFile("docs/deep/big.bin"); err != nil || !bytes.Equal(b, big) {
		t.Fatalf("big: %d bytes, %v", len(b), err)
	}
	if err := fstest.TestFS(f, "docs/a.txt", "docs/deep/big.bin", "top"); err != nil {
		t.Fatal(err)
	}
	if err := f.Mkdir("docs"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("mkdir existing: %v", err)
	}
	if err := f.Mkdir("nope/x"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("mkdir without parent: %v", err)
	}
	if err := f.Remove("docs"); err == nil {
		t.Fatal("removed a non-empty directory")
	}
	if err := f.WriteFile("docs", []byte("x")); err == nil {
		t.Fatal("wrote over a directory")
	}
	if _, err := f.Stat("../x"); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("invalid path: %v", err)
	}

	// WriteAt across a chunk boundary, past the end (a hole reads as zeros)
	must(t, f.WriteFile("w", []byte("0123456789")))
	if _, err := f.WriteAt("w", []byte("AB"), ChunkSize-1); err != nil {
		t.Fatal(err)
	}
	b, _ := f.ReadFile("w")
	want := make([]byte, ChunkSize+1)
	copy(want, "0123456789")
	copy(want[ChunkSize-1:], "AB")
	if !bytes.Equal(b, want) {
		t.Fatalf("WriteAt: got %d bytes", len(b))
	}
	p := make([]byte, 4)
	if n, err := f.ReadAt("w", p, int64(len(want))-2); n != 2 || err != io.EOF || string(p[:2]) != "AB" {
		t.Fatalf("short ReadAt: %d %v %q", n, err, p[:n])
	}
	if _, err := f.WriteAt("missing", []byte("x"), 0); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("WriteAt of a missing file: %v", err)
	}

	// Truncate down into a chunk, then up again: the gap is zeros
	must(t, f.Truncate("docs/deep/big.bin", ChunkSize+10))
	must(t, f.Truncate("docs/deep/big.bin", 2*ChunkSize))
	b, _ = f.ReadFile("docs/deep/big.bin")
	if len(b) != 2*ChunkSize || !bytes.Equal(b[:ChunkSize+10], big[:ChunkSize+10]) || !bytes.Equal(b[ChunkSize+10:], make([]byte, ChunkSize-10)) {
		t.Fatal("truncate down/up")
	}

	// Create streams
	w, err := f.Create("stream")
	must(t, err)
	for i := range 5 {
		fmt.Fprintf(w, "line %d\n", i)
	}
	must(t, w.Close())
	if b, _ := f.ReadFile("stream"); string(b) != "line 0\nline 1\nline 2\nline 3\nline 4\n" {
		t.Fatalf("stream: %q", b)
	}

	// Rename: a file over a file, a directory to a new place, not into itself
	must(t, f.Rename("stream", "docs/a.txt"))
	if b, _ := f.ReadFile("docs/a.txt"); !bytes.HasPrefix(b, []byte("line 0")) {
		t.Fatalf("rename over: %q", b)
	}
	if _, err := f.Stat("stream"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("rename left the source")
	}
	must(t, f.Rename("docs/deep", "deep2"))
	if err := f.Rename("deep2", "deep2/inner"); err == nil {
		t.Fatal("moved a directory into itself")
	}
	if _, err := f.Stat("deep2/big.bin"); err != nil {
		t.Fatal(err)
	}
	must(t, f.Remove("deep2/big.bin"))
	must(t, f.Remove("deep2"))
	ents, err := f.ReadDir(".")
	must(t, err)
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if fmt.Sprint(names) != "[docs top w]" {
		t.Fatalf("root: %v", names)
	}
	must(t, f.Check())
	if f.Type() != "sqlfs" || f.Label() != "TEST" || !f.Writable() {
		t.Fatal("volume identity")
	}
}

// What's written is there after unmounting and mounting again; the WAL
// lives in its own region and is checkpointed away on Close.
func TestRemount(t *testing.T) {
	d := newDisk()
	f := format(t, d)
	must(t, f.Mkdir("a"))
	data := pattern(200<<10, 7)
	must(t, f.WriteFile("a/data", data))
	if sb := f.Device().Superblock(); sb.WALLength == 0 {
		t.Fatal("no WAL written: not in WAL mode?")
	}
	must(t, f.Close())
	sb := mustOpen(t, d)
	if sb.WALLength != 0 || sb.DBLength == 0 || sb.DBLength%sqlraw.Align != 0 {
		t.Fatalf("after close: %+v", sb)
	}
	g := mount(t, d)
	defer g.Close()
	if b, err := g.ReadFile("a/data"); err != nil || !bytes.Equal(b, data) {
		t.Fatalf("after remount: %d bytes, %v", len(b), err)
	}
	if g.Label() != "TEST" {
		t.Fatalf("label %q", g.Label())
	}
	must(t, g.Check())
	// the database uses 16 KiB pages and WAL mode, as designed
	g.mu.Lock()
	ps, _ := g.queryInt("PRAGMA page_size")
	jm, _ := g.queryText("PRAGMA journal_mode")
	lm, _ := g.queryText("PRAGMA locking_mode")
	g.mu.Unlock()
	if ps != 16384 || jm != "wal" || lm != "exclusive" {
		t.Fatalf("page_size %d, journal_mode %s, locking_mode %s", ps, jm, lm)
	}
}

func mustOpen(t *testing.T, d block.Device) sqlraw.Superblock {
	t.Helper()
	o, err := sqlraw.Open(context.Background(), d)
	must(t, err)
	defer o.Close()
	return o.Superblock()
}

// crashDisk has a volatile write cache: writes are visible to reads but
// reach the medium only on Flush; crash loses whatever wasn't flushed.
type crashDisk struct {
	*block.Mem
	mu      sync.Mutex
	pending map[uint64][]byte
}

func newCrashDisk() *crashDisk { return &crashDisk{Mem: newDisk(), pending: map[uint64][]byte{}} }

func (c *crashDisk) WriteBlocks(ctx context.Context, lba uint64, p []byte) error {
	if err := block.Check(c, lba, p); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	bs := c.BlockSize()
	for i := 0; i < len(p); i += bs {
		c.pending[lba+uint64(i/bs)] = append([]byte(nil), p[i:i+bs]...)
	}
	return nil
}

func (c *crashDisk) ReadBlocks(ctx context.Context, lba uint64, p []byte) error {
	if err := c.Mem.ReadBlocks(ctx, lba, p); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	bs := c.BlockSize()
	for i := 0; i < len(p); i += bs {
		if b, ok := c.pending[lba+uint64(i/bs)]; ok {
			copy(p[i:], b)
		}
	}
	return nil
}

func (c *crashDisk) Flush(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for lba, b := range c.pending {
		c.Mem.WriteBlocks(ctx, lba, b)
	}
	clear(c.pending)
	return nil
}

// crash returns what's on the medium: unflushed writes are gone.
func (c *crashDisk) crash() *block.Mem {
	m := newDisk()
	m.WriteBlocks(context.Background(), 0, c.Mem.Bytes())
	return m
}

// Power loss after a change returned: the change survives (each change is
// a synchronous WAL commit), and the database is intact. Power loss without
// Close, so nothing was checkpointed: recovery replays the WAL.
func TestCrashKeepsCommitted(t *testing.T) {
	d := newCrashDisk()
	f := format(t, d)
	want := map[string][]byte{}
	for i := range 20 {
		name := fmt.Sprintf("f%02d", i)
		data := pattern(10<<10+i*3000, uint64(i))
		must(t, f.WriteFile(name, data))
		want[name] = data
	}
	must(t, f.Remove("f03"))
	delete(want, "f03")
	must(t, f.Rename("f04", "renamed"))
	want["renamed"] = want["f04"]
	delete(want, "f04")
	// pull the plug: no Close, unflushed device cache lost
	after := d.crash()
	g := mount(t, after)
	defer g.Close()
	must(t, g.Check())
	ents, err := g.ReadDir(".")
	must(t, err)
	if len(ents) != len(want) {
		t.Fatalf("%d files after the crash, want %d", len(ents), len(want))
	}
	for name, data := range want {
		if b, err := g.ReadFile(name); err != nil || !bytes.Equal(b, data) {
			t.Fatalf("%s after the crash: %d bytes, %v", name, len(b), err)
		}
	}
	f.Close()
}

// A torn newest superblock (lengths one sync behind) loses nothing: the
// lengths are recovered from the database header and the WAL's frames.
func TestTornSuperblockAfterActivity(t *testing.T) {
	d := newDisk()
	f := format(t, d)
	for i := range 10 {
		must(t, f.WriteFile(fmt.Sprintf("g%d", i), pattern(100<<10, uint64(i))))
	}
	sb := f.Device().Superblock()
	raw := d.Bytes()
	// tear whichever slot holds the newest generation
	slot := 0x4000
	if sb.Generation%2 == 1 {
		slot = 0
	}
	raw[slot+200] ^= 0xff
	d.WriteBlocks(context.Background(), uint64(slot/4096), raw[slot:slot+4096])
	g := mount(t, d)
	defer g.Close()
	must(t, g.Check())
	for i := range 10 {
		if b, err := g.ReadFile(fmt.Sprintf("g%d", i)); err != nil || !bytes.Equal(b, pattern(100<<10, uint64(i))) {
			t.Fatalf("g%d: %v", i, err)
		}
	}
	f.Close()
}

// A device that can't be written mounts read-only and sees a cleanly
// closed filesystem's contents.
func TestReadOnlyMount(t *testing.T) {
	d := newDisk()
	f := format(t, d)
	must(t, f.WriteFile("x", []byte("kept")))
	must(t, f.Close())
	g := mount(t, roDisk{d})
	defer g.Close()
	if g.Writable() {
		t.Fatal("read-only device mounted writable")
	}
	if b, err := g.ReadFile("x"); err != nil || string(b) != "kept" {
		t.Fatalf("read: %q %v", b, err)
	}
	if err := g.WriteFile("y", nil); err == nil {
		t.Fatal("wrote to a read-only mount")
	}
}

type roDisk struct{ m *block.Mem }

func (r roDisk) BlockSize() int { return r.m.BlockSize() }
func (r roDisk) Blocks() uint64 { return r.m.Blocks() }
func (r roDisk) ReadBlocks(ctx context.Context, lba uint64, p []byte) error {
	return r.m.ReadBlocks(ctx, lba, p)
}

// A full device fails the write cleanly and stays usable.
func TestFull(t *testing.T) {
	d := block.NewMem(4096, (8<<20)/4096) // 8 MiB: a ~6 MiB database region
	f := format(t, d)
	defer f.Close()
	var err error
	for i := 0; i < 100 && err == nil; i++ {
		err = f.WriteFile(fmt.Sprintf("big%d", i), pattern(1<<20, uint64(i)))
	}
	if err == nil {
		t.Fatal("8 MiB device took 100 MiB")
	}
	must(t, f.WriteFile("small", []byte("still works")))
	must(t, f.Check())
}

func TestProbe(t *testing.T) {
	d := newDisk()
	if Probe(block.NewReader(context.Background(), d)) {
		t.Fatal("blank disk probed as sqlfs")
	}
	format(t, d).Close()
	if !Probe(block.NewReader(context.Background(), d)) {
		t.Fatal("sqlfs not probed")
	}
}

// An open file follows the file, not its path, and its chunk cache never
// shows data that changed after it was cached.
func TestOpenFileFollowsChanges(t *testing.T) {
	f := format(t, newDisk())
	defer f.Close()
	must(t, f.WriteFile("a", bytes.Repeat([]byte("x"), ChunkSize+10)))
	o, err := f.Open("a")
	must(t, err)
	r := o.(io.ReaderAt)
	b := make([]byte, 3)
	if _, err := r.ReadAt(b, 5); err != nil || string(b) != "xxx" {
		t.Fatalf("first read: %q %v", b, err)
	}
	if _, err := f.WriteAt("a", []byte("YYY"), 5); err != nil { // same cached chunk
		t.Fatal(err)
	}
	if _, err := r.ReadAt(b, 5); err != nil || string(b) != "YYY" {
		t.Fatalf("read after a write: %q %v", b, err)
	}
	must(t, f.Rename("a", "b"))
	must(t, f.Truncate("b", 7))
	if n, err := r.ReadAt(b, 5); n != 2 || err != io.EOF || string(b[:2]) != "YY" {
		t.Fatalf("read after rename and truncate: %d %q %v", n, b[:n], err)
	}
	if st, _ := o.Stat(); st.Size() != 7 {
		t.Fatalf("stat after truncate: %d", st.Size())
	}
	must(t, f.Remove("b"))
	if _, err := r.ReadAt(b, 0); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read after remove: %v", err)
	}
}
