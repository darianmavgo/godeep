package nfs3

// Every test here talks to a real Server over a real loopback TCP
// connection with real record-marked ONC-RPC v2 calls. The file systems
// are ordinary io/fs.FS values (fstest.MapFS): the software the server is
// built to serve, not a stand-in for hardware.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"runtime"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

// linkFS exposes a MapFS through exactly fs.FS + fs.ReadLinkFS.
type linkFS struct{ m fstest.MapFS }

func (l linkFS) Open(name string) (fs.File, error)      { return l.m.Open(name) }
func (l linkFS) ReadLink(name string) (string, error)   { return l.m.ReadLink(name) }
func (l linkFS) Lstat(name string) (fs.FileInfo, error) { return l.m.Lstat(name) }

// lstatOnlyFS can tell links apart but cannot read them.
type lstatOnlyFS struct{ m fstest.MapFS }

func (l lstatOnlyFS) Open(name string) (fs.File, error)      { return l.m.Open(name) }
func (l lstatOnlyFS) Lstat(name string) (fs.FileInfo, error) { return l.m.Lstat(name) }

// openOnlyFS hides every optional interface, including io.ReaderAt on files.
type openOnlyFS struct{ m fstest.MapFS }

func (o openOnlyFS) Open(name string) (fs.File, error) {
	f, err := o.m.Open(name)
	if err != nil {
		return nil, err
	}
	return plainFile{f}, nil
}

type plainFile struct{ f fs.File }

func (p plainFile) Stat() (fs.FileInfo, error) { return p.f.Stat() }
func (p plainFile) Read(b []byte) (int, error) { return p.f.Read(b) }
func (p plainFile) Close() error               { return p.f.Close() }
func (p plainFile) ReadDir(n int) ([]fs.DirEntry, error) {
	if d, ok := p.f.(fs.ReadDirFile); ok {
		return d.ReadDir(n)
	}
	return nil, errors.New("not a directory")
}

var t0 = time.Date(2026, 12, 20, 12, 0, 0, 500, time.UTC)

const helloData = "hello, world\n"

func bigData() []byte {
	b := make([]byte, 200<<10+123)
	for i := range b {
		b[i] = byte(i*7 + i>>8)
	}
	return b
}

const manyFiles = 300

func testMap() fstest.MapFS {
	m := fstest.MapFS{
		"hello.txt":     {Data: []byte(helloData), Mode: 0o644, ModTime: t0},
		"big.bin":       {Data: bigData(), Mode: 0o600, ModTime: t0},
		"run.sh":        {Data: []byte("#!/bin/sh\n"), Mode: 0o755, ModTime: t0},
		"dir":           {Mode: fs.ModeDir | 0o755, ModTime: t0},
		"dir/a.txt":     {Data: []byte("A"), Mode: 0o644, ModTime: t0},
		"dir/sub/b.txt": {Data: []byte("BB"), Mode: 0o644, ModTime: t0},
		"empty":         {Mode: fs.ModeDir | 0o755, ModTime: t0},
		"link":          {Data: []byte("hello.txt"), Mode: fs.ModeSymlink | 0o777, ModTime: t0},
		"dirlink":       {Data: []byte("dir"), Mode: fs.ModeSymlink | 0o777, ModTime: t0},
	}
	for i := range manyFiles {
		m[fmt.Sprintf("many/f%03d.txt", i)] = &fstest.MapFile{Data: []byte(fmt.Sprint(i)), Mode: 0o644, ModTime: t0}
	}
	return m
}

// start serves fsys on 127.0.0.1 and stops it when the test ends.
func start(t testing.TB, fsys fs.FS, opts Options) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	srv := NewServer(fsys, opts)
	go func() { done <- srv.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("Serve returned %v, want context.Canceled", err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("Serve did not return after cancel")
		}
	})
	return ln.Addr().String()
}

// ---- RPC client ----

type client struct {
	t   testing.TB
	c   net.Conn
	br  *bufio.Reader
	xid uint32
	// cred used for calls; default AUTH_SYS.
	credFlavor uint32
	credBody   []byte
}

func authSysBody() []byte {
	var w xdrWriter
	w.u32(12345)
	w.str("testhost")
	w.u32(501)
	w.u32(20)
	w.u32(2)
	w.u32(20)
	w.u32(12)
	return w.b
}

func dial(t testing.TB, addr string) *client {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return &client{t: t, c: c, br: bufio.NewReader(c), xid: 0x1000, credFlavor: authSys, credBody: authSysBody()}
}

func callMsg(xid, rpcvers, prog, vers, proc, credFlavor uint32, credBody, args []byte) []byte {
	var w xdrWriter
	w.u32(xid)
	w.u32(rpcCall)
	w.u32(rpcvers)
	w.u32(prog)
	w.u32(vers)
	w.u32(proc)
	w.u32(credFlavor)
	w.opaque(credBody)
	w.u32(authNone)
	w.opaque(nil)
	w.b = append(w.b, args...)
	return w.b
}

func frame(msg []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, 0x80000000|uint32(len(msg)))
	return append(out, msg...)
}

type replyMsg struct {
	xid        uint32
	replyStat  uint32
	acceptStat uint32 // when accepted
	rejectStat uint32 // when denied
	low, high  uint32 // PROG_MISMATCH / RPC_MISMATCH
	authStat   uint32
	body       *xdrReader
}

func (c *client) send(prog, vers, proc uint32, args []byte) uint32 {
	c.t.Helper()
	c.xid++
	if _, err := c.c.Write(frame(callMsg(c.xid, 2, prog, vers, proc, c.credFlavor, c.credBody, args))); err != nil {
		c.t.Fatal(err)
	}
	return c.xid
}

func (c *client) recv() replyMsg {
	c.t.Helper()
	c.c.SetReadDeadline(time.Now().Add(10 * time.Second))
	msg, err := readRecord(c.br, maxMessage)
	if err != nil {
		c.t.Fatalf("reading reply: %v", err)
	}
	if len(msg)%4 != 0 {
		c.t.Fatalf("reply length %d is not a multiple of 4", len(msg))
	}
	r := &xdrReader{b: msg}
	var rep replyMsg
	rep.xid = r.u32()
	if mt := r.u32(); mt != rpcReply {
		c.t.Fatalf("msg_type %d, want REPLY", mt)
	}
	rep.replyStat = r.u32()
	switch rep.replyStat {
	case msgAccepted:
		if f := r.u32(); f != authNone {
			c.t.Fatalf("verifier flavor %d", f)
		}
		if v := r.opaque(400); len(v) != 0 {
			c.t.Fatalf("verifier body %x", v)
		}
		rep.acceptStat = r.u32()
		if rep.acceptStat == acceptProgMismatch {
			rep.low, rep.high = r.u32(), r.u32()
		}
	case msgDenied:
		rep.rejectStat = r.u32()
		if rep.rejectStat == rejectRPCMismatch {
			rep.low, rep.high = r.u32(), r.u32()
		} else {
			rep.authStat = r.u32()
		}
	default:
		c.t.Fatalf("reply_stat %d", rep.replyStat)
	}
	if r.err != nil {
		c.t.Fatalf("reply header: %v", r.err)
	}
	rep.body = r
	return rep
}

func (c *client) call(prog, vers, proc uint32, args []byte) replyMsg {
	c.t.Helper()
	xid := c.send(prog, vers, proc, args)
	rep := c.recv()
	if rep.xid != xid {
		c.t.Fatalf("reply xid %#x, want %#x", rep.xid, xid)
	}
	return rep
}

// ok makes a call that must succeed at the RPC level and returns the body.
func (c *client) ok(prog, vers, proc uint32, args []byte) *xdrReader {
	c.t.Helper()
	rep := c.call(prog, vers, proc, args)
	if rep.replyStat != msgAccepted || rep.acceptStat != acceptSuccess {
		c.t.Fatalf("prog %d proc %d: reply %d accept %d", prog, proc, rep.replyStat, rep.acceptStat)
	}
	return rep.body
}

// done checks the whole result body was consumed: the reply had exactly
// the shape the test decoded.
func done(t testing.TB, r *xdrReader) {
	t.Helper()
	if r.err != nil {
		t.Fatalf("decoding result: %v", r.err)
	}
	if len(r.b) != 0 {
		t.Fatalf("%d unexpected trailing bytes in result: %x", len(r.b), r.b)
	}
}

type attr struct {
	typ, mode, nlink, uid, gid uint32
	size, used                 uint64
	rdev1, rdev2               uint32
	fsid, fileid               uint64
	atime, mtime, ctime        [2]uint32
}

func readFattr(r *xdrReader) attr {
	var a attr
	a.typ, a.mode, a.nlink, a.uid, a.gid = r.u32(), r.u32(), r.u32(), r.u32(), r.u32()
	a.size, a.used = r.u64(), r.u64()
	a.rdev1, a.rdev2 = r.u32(), r.u32()
	a.fsid, a.fileid = r.u64(), r.u64()
	a.atime = [2]uint32{r.u32(), r.u32()}
	a.mtime = [2]uint32{r.u32(), r.u32()}
	a.ctime = [2]uint32{r.u32(), r.u32()}
	return a
}

func readPostOp(r *xdrReader) *attr {
	if !r.boolean() {
		return nil
	}
	a := readFattr(r)
	return &a
}

func readWcc(t testing.TB, r *xdrReader) *attr {
	t.Helper()
	if r.boolean() {
		t.Fatalf("unexpected pre_op_attr")
	}
	return readPostOp(r)
}

func fhArg(fh []byte) []byte {
	var w xdrWriter
	w.opaque(fh)
	return w.b
}

// ---- NFS/MOUNT helpers ----

func (c *client) mnt(p string) (uint32, []byte) {
	c.t.Helper()
	var w xdrWriter
	w.str(p)
	r := c.ok(progMount, 3, mountMnt, w.b)
	st := r.u32()
	var fh []byte
	if st == mnt3OK {
		fh = r.opaque(64)
		n := r.u32()
		var flavors []uint32
		for range n {
			flavors = append(flavors, r.u32())
		}
		if len(flavors) != 2 || flavors[0] != authSys || flavors[1] != authNone {
			c.t.Fatalf("auth flavors %v", flavors)
		}
	}
	done(c.t, r)
	return st, fh
}

func (c *client) root() []byte {
	c.t.Helper()
	st, fh := c.mnt("/")
	if st != mnt3OK {
		c.t.Fatalf("MNT / = %d", st)
	}
	return fh
}

func (c *client) getattr(fh []byte) (uint32, attr) {
	c.t.Helper()
	r := c.ok(progNFS, 3, procGetattr, fhArg(fh))
	st := r.u32()
	var a attr
	if st == nfsOK {
		a = readFattr(r)
	}
	done(c.t, r)
	return st, a
}

func (c *client) lookup(dir []byte, name string) (uint32, []byte, *attr) {
	c.t.Helper()
	var w xdrWriter
	w.opaque(dir)
	w.str(name)
	r := c.ok(progNFS, 3, procLookup, w.b)
	st := r.u32()
	var fh []byte
	var a *attr
	if st == nfsOK {
		fh = r.opaque(64)
		a = readPostOp(r)
		if a == nil {
			c.t.Fatalf("LOOKUP %q: no object attributes", name)
		}
	}
	readPostOp(r) // dir attributes
	done(c.t, r)
	return st, fh, a
}

// walk looks up a slash path from the root.
func (c *client) walk(root []byte, names ...string) []byte {
	c.t.Helper()
	fh := root
	for _, n := range names {
		st, next, _ := c.lookup(fh, n)
		if st != nfsOK {
			c.t.Fatalf("LOOKUP %q = %d", n, st)
		}
		fh = next
	}
	return fh
}

func (c *client) read(fh []byte, off uint64, count uint32) (uint32, []byte, bool) {
	c.t.Helper()
	var w xdrWriter
	w.opaque(fh)
	w.u64(off)
	w.u32(count)
	r := c.ok(progNFS, 3, procRead, w.b)
	st := r.u32()
	a := readPostOp(r)
	var data []byte
	var eof bool
	if st == nfsOK {
		if a == nil {
			c.t.Fatalf("READ: no attributes")
		}
		n := r.u32()
		eof = r.boolean()
		data = r.opaque(maxRead)
		if int(n) != len(data) {
			c.t.Fatalf("READ count %d but %d bytes", n, len(data))
		}
	}
	done(c.t, r)
	return st, data, eof
}

func (c *client) readFile(fh []byte, chunk uint32) []byte {
	c.t.Helper()
	var out []byte
	for {
		st, data, eof := c.read(fh, uint64(len(out)), chunk)
		if st != nfsOK {
			c.t.Fatalf("READ = %d", st)
		}
		out = append(out, data...)
		if eof {
			return out
		}
		if len(data) == 0 {
			c.t.Fatalf("READ returned no data without eof")
		}
	}
}

type dirEnt struct {
	fileid uint64
	name   string
	cookie uint64
	attr   *attr
	fh     []byte
}

func (c *client) readdir(fh []byte, cookie uint64, count uint32) (uint32, []dirEnt, bool) {
	c.t.Helper()
	var w xdrWriter
	w.opaque(fh)
	w.u64(cookie)
	w.fixed(make([]byte, 8))
	w.u32(count)
	r := c.ok(progNFS, 3, procReaddir, w.b)
	st := r.u32()
	readPostOp(r)
	var ents []dirEnt
	var eof bool
	if st == nfsOK {
		r.fixed(8)
		for r.boolean() {
			ents = append(ents, dirEnt{fileid: r.u64(), name: r.str(255), cookie: r.u64()})
		}
		eof = r.boolean()
	}
	done(c.t, r)
	return st, ents, eof
}

func (c *client) readdirplus(fh []byte, cookie uint64, dircount, maxcount uint32) (uint32, []dirEnt, bool) {
	c.t.Helper()
	var w xdrWriter
	w.opaque(fh)
	w.u64(cookie)
	w.fixed(make([]byte, 8))
	w.u32(dircount)
	w.u32(maxcount)
	r := c.ok(progNFS, 3, procReaddirplus, w.b)
	st := r.u32()
	readPostOp(r)
	var ents []dirEnt
	var eof bool
	if st == nfsOK {
		r.fixed(8)
		for r.boolean() {
			e := dirEnt{fileid: r.u64(), name: r.str(255), cookie: r.u64()}
			e.attr = readPostOp(r)
			if r.boolean() {
				e.fh = r.opaque(64)
			}
			ents = append(ents, e)
		}
		eof = r.boolean()
	}
	done(c.t, r)
	return st, ents, eof
}

// listAll pages through a directory and checks the cookies on the way.
func (c *client) listAll(fh []byte, plus bool, dircount, count uint32) ([]dirEnt, int) {
	c.t.Helper()
	var all []dirEnt
	var cookie uint64
	pages := 0
	for {
		var st uint32
		var ents []dirEnt
		var eof bool
		if plus {
			st, ents, eof = c.readdirplus(fh, cookie, dircount, count)
		} else {
			st, ents, eof = c.readdir(fh, cookie, count)
		}
		if st != nfsOK {
			c.t.Fatalf("READDIR(plus=%v) cookie %d = %d", plus, cookie, st)
		}
		pages++
		for _, e := range ents {
			if e.cookie != cookie+1 {
				c.t.Fatalf("entry %q cookie %d after %d", e.name, e.cookie, cookie)
			}
			cookie = e.cookie
		}
		all = append(all, ents...)
		if eof {
			return all, pages
		}
		if len(ents) == 0 {
			c.t.Fatalf("empty page without eof")
		}
		if pages > 10000 {
			c.t.Fatalf("too many pages")
		}
	}
}

func names(ents []dirEnt) []string {
	var out []string
	for _, e := range ents {
		out = append(out, e.name)
	}
	return out
}

// ---- tests ----

func TestMountProtocol(t *testing.T) {
	c := dial(t, start(t, linkFS{testMap()}, Options{}))

	done(t, c.ok(progMount, 3, mountNull, nil))

	fh := c.root()
	if !bytes.Equal(fh, encodeFH(rootID)) {
		t.Fatalf("root handle %x, want %x", fh, encodeFH(rootID))
	}
	if st, _ := c.mnt("/nope"); st != mnt3NoEnt {
		t.Fatalf("MNT /nope = %d, want NOENT", st)
	}
	if st, _ := c.mnt("/hello.txt"); st != mnt3NotDir {
		t.Fatalf("MNT /hello.txt = %d, want NOTDIR", st)
	}
	st, sub := c.mnt("/dir")
	if st != mnt3OK || bytes.Equal(sub, fh) {
		t.Fatalf("MNT /dir = %d %x", st, sub)
	}
	if st, a := c.getattr(sub); st != nfsOK || a.typ != nf3Dir {
		t.Fatalf("GETATTR(/dir) = %d %+v", st, a)
	}

	r := c.ok(progMount, 3, mountExport, nil)
	if !r.boolean() || r.str(1024) != "/" || r.boolean() || r.boolean() {
		t.Fatalf("EXPORT body wrong")
	}
	done(t, r)

	r = c.ok(progMount, 3, mountDump, nil)
	if r.boolean() {
		t.Fatalf("DUMP not empty")
	}
	done(t, r)

	var w xdrWriter
	w.str("/")
	done(t, c.ok(progMount, 3, mountUmnt, w.b))
	done(t, c.ok(progMount, 3, mountUmntall, nil))
}

func TestMountExportPath(t *testing.T) {
	c := dial(t, start(t, testMap(), Options{ExportPath: "/srv/linux"}))
	if st, fh := c.mnt("/srv/linux"); st != mnt3OK || !bytes.Equal(fh, encodeFH(rootID)) {
		t.Fatalf("MNT export = %d %x", st, fh)
	}
	if st, _ := c.mnt("/srv/linux/dir/sub"); st != mnt3OK {
		t.Fatalf("MNT below export = %d", st)
	}
	if st, _ := c.mnt("/"); st != mnt3NoEnt {
		t.Fatalf("MNT / outside export = %d", st)
	}
	if st, _ := c.mnt("/srv/linuxx"); st != mnt3NoEnt {
		t.Fatalf("MNT sibling prefix = %d", st)
	}
	r := c.ok(progMount, 3, mountExport, nil)
	if !r.boolean() || r.str(1024) != "/srv/linux" {
		t.Fatalf("EXPORT path wrong")
	}
}

func TestNFSInfo(t *testing.T) {
	c := dial(t, start(t, linkFS{testMap()}, Options{Owner: &Owner{UID: 501, GID: 20}, FSID: 77}))
	done(t, c.ok(progNFS, 3, procNull, nil))
	root := c.root()

	st, a := c.getattr(root)
	if st != nfsOK || a.typ != nf3Dir || a.fileid != rootID || a.fsid != 77 || a.uid != 501 || a.gid != 20 || a.nlink != 2 {
		t.Fatalf("GETATTR root = %d %+v", st, a)
	}
	if a.mode&0o555 != 0o555 {
		t.Fatalf("root mode %o not readable", a.mode)
	}

	r := c.ok(progNFS, 3, procFsinfo, fhArg(root))
	if r.u32() != nfsOK || readPostOp(r) == nil {
		t.Fatalf("FSINFO status")
	}
	got := []uint32{r.u32(), r.u32(), r.u32(), r.u32(), r.u32(), r.u32(), r.u32()}
	want := []uint32{65536, 65536, 4096, 65536, 65536, 4096, 65536}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("FSINFO sizes %v, want %v", got, want)
	}
	if mfs := r.u64(); mfs != 0x7fffffffffffffff {
		t.Fatalf("maxfilesize %#x", mfs)
	}
	if s, ns := r.u32(), r.u32(); s != 1 || ns != 0 {
		t.Fatalf("time_delta %d.%d", s, ns)
	}
	if p := r.u32(); p != 0x1b {
		t.Fatalf("properties %#x", p)
	}
	done(t, r)

	r = c.ok(progNFS, 3, procFsstat, fhArg(root))
	if r.u32() != nfsOK || readPostOp(r) == nil {
		t.Fatalf("FSSTAT status")
	}
	for i := range 6 {
		if v := r.u64(); v == 0 {
			t.Fatalf("FSSTAT field %d is zero", i)
		}
	}
	r.u32()
	done(t, r)

	r = c.ok(progNFS, 3, procPathconf, fhArg(root))
	if r.u32() != nfsOK || readPostOp(r) == nil {
		t.Fatalf("PATHCONF status")
	}
	if lm, nm := r.u32(), r.u32(); lm != 32767 || nm != 255 {
		t.Fatalf("linkmax %d name_max %d", lm, nm)
	}
	if b := []bool{r.boolean(), r.boolean(), r.boolean(), r.boolean()}; fmt.Sprint(b) != "[true true false true]" {
		t.Fatalf("pathconf bools %v", b)
	}
	done(t, r)
}

func TestFSStatOption(t *testing.T) {
	want := FSStat{1, 2, 3, 4, 5, 6}
	c := dial(t, start(t, testMap(), Options{Stat: func(context.Context) FSStat { return want }}))
	r := c.ok(progNFS, 3, procFsstat, fhArg(c.root()))
	r.u32()
	readPostOp(r)
	got := FSStat{r.u64(), r.u64(), r.u64(), r.u64(), r.u64(), r.u64()}
	r.u32()
	done(t, r)
	if got != want {
		t.Fatalf("FSSTAT %+v, want %+v", got, want)
	}
}

func TestLookup(t *testing.T) {
	c := dial(t, start(t, linkFS{testMap()}, Options{}))
	root := c.root()

	st, hello, a := c.lookup(root, "hello.txt")
	if st != nfsOK || a.typ != nf3Reg || a.size != uint64(len(helloData)) || a.mode != 0o644 {
		t.Fatalf("LOOKUP hello.txt = %d %+v", st, a)
	}
	if a.mtime != [2]uint32{uint32(t0.Unix()), 500} {
		t.Fatalf("mtime %v", a.mtime)
	}
	st, dir, a := c.lookup(root, "dir")
	if st != nfsOK || a.typ != nf3Dir {
		t.Fatalf("LOOKUP dir = %d %+v", st, a)
	}
	st, sub, _ := c.lookup(dir, "sub")
	if st != nfsOK {
		t.Fatalf("LOOKUP dir/sub = %d", st)
	}
	if st, fh, _ := c.lookup(sub, "b.txt"); st != nfsOK || c.readFile(fh, 4096) == nil {
		t.Fatalf("LOOKUP dir/sub/b.txt = %d", st)
	}

	// "." and "..".
	if st, fh, _ := c.lookup(dir, "."); st != nfsOK || !bytes.Equal(fh, dir) {
		t.Fatalf("LOOKUP dir/. = %d %x", st, fh)
	}
	if st, fh, _ := c.lookup(sub, ".."); st != nfsOK || !bytes.Equal(fh, dir) {
		t.Fatalf("LOOKUP dir/sub/.. = %d %x, want %x", st, fh, dir)
	}
	if st, fh, _ := c.lookup(dir, ".."); st != nfsOK || !bytes.Equal(fh, root) {
		t.Fatalf("LOOKUP dir/.. = %d %x", st, fh)
	}
	if st, fh, _ := c.lookup(root, ".."); st != nfsOK || !bytes.Equal(fh, root) {
		t.Fatalf("LOOKUP /.. = %d %x", st, fh)
	}

	// Symlinks are links, not their targets.
	if st, _, a := c.lookup(root, "link"); st != nfsOK || a.typ != nf3Lnk {
		t.Fatalf("LOOKUP link = %d %+v", st, a)
	}

	// Handles are stable.
	if _, again, _ := c.lookup(root, "hello.txt"); !bytes.Equal(again, hello) {
		t.Fatalf("handle changed: %x then %x", hello, again)
	}

	for _, bad := range []struct {
		dir  []byte
		name string
		want uint32
	}{
		{root, "missing", nfsErrNoEnt},
		{root, "", nfsErrNoEnt},
		{root, "dir/a.txt", nfsErrNoEnt},
		{root, string(bytes.Repeat([]byte("x"), 256)), nfsErrNameLong},
		{hello, "x", nfsErrNotDir},
		{encodeFH(999999), "x", nfsErrStale},
		{[]byte{1, 2, 3}, "x", nfsErrBadHandle},
	} {
		if st, _, _ := c.lookup(bad.dir, bad.name); st != bad.want {
			t.Errorf("LOOKUP(%x, %.20q) = %d, want %d", bad.dir, bad.name, st, bad.want)
		}
	}
	if st, _ := c.getattr(encodeFH(424242)); st != nfsErrStale {
		t.Fatalf("GETATTR unknown handle = %d", st)
	}
	if st, _ := c.getattr(make([]byte, 16)); st != nfsErrBadHandle {
		t.Fatalf("GETATTR 16-byte handle = %d", st)
	}
}

func TestAccess(t *testing.T) {
	c := dial(t, start(t, linkFS{testMap()}, Options{}))
	root := c.root()
	access := func(fh []byte, want uint32) uint32 {
		var w xdrWriter
		w.opaque(fh)
		w.u32(want)
		r := c.ok(progNFS, 3, procAccess, w.b)
		if st := r.u32(); st != nfsOK {
			t.Fatalf("ACCESS = %d", st)
		}
		if readPostOp(r) == nil {
			t.Fatalf("ACCESS: no attributes")
		}
		got := r.u32()
		done(t, r)
		return got
	}
	const all = 0x3f
	if got := access(root, all); got != accessRead|accessLookup|accessExecute {
		t.Fatalf("ACCESS(root) = %#x", got)
	}
	hello := c.walk(root, "hello.txt")
	if got := access(hello, all); got != accessRead {
		t.Fatalf("ACCESS(hello.txt) = %#x", got)
	}
	if got := access(c.walk(root, "run.sh"), all); got != accessRead|accessExecute {
		t.Fatalf("ACCESS(run.sh) = %#x", got)
	}
	if got := access(hello, accessModify|accessExtend|accessDelete); got != 0 {
		t.Fatalf("ACCESS write bits granted: %#x", got)
	}
}

func TestRead(t *testing.T) {
	for _, tc := range []struct {
		name string
		fsys fs.FS
	}{
		{"ReaderAt", linkFS{testMap()}},
		{"SequentialOnly", openOnlyFS{testMap()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := dial(t, start(t, tc.fsys, Options{}))
			root := c.root()
			hello := c.walk(root, "hello.txt")

			st, data, eof := c.read(hello, 0, 4096)
			if st != nfsOK || string(data) != helloData || !eof {
				t.Fatalf("READ hello = %d %q %v", st, data, eof)
			}
			st, data, eof = c.read(hello, 7, 5)
			if st != nfsOK || string(data) != "world" || eof {
				t.Fatalf("READ hello[7:12] = %d %q %v", st, data, eof)
			}
			st, data, eof = c.read(hello, 7, 6)
			if st != nfsOK || string(data) != "world\n" || !eof {
				t.Fatalf("READ to end = %d %q eof=%v", st, data, eof)
			}
			st, data, eof = c.read(hello, 1000, 10)
			if st != nfsOK || len(data) != 0 || !eof {
				t.Fatalf("READ past EOF = %d %q %v", st, data, eof)
			}
			st, data, eof = c.read(hello, ^uint64(0), 10)
			if st != nfsOK || len(data) != 0 || !eof {
				t.Fatalf("READ at max offset = %d %q %v", st, data, eof)
			}

			big := c.walk(root, "big.bin")
			want := bigData()
			for _, chunk := range []uint32{65536, 4096, 999, 1 << 22} {
				if got := c.readFile(big, chunk); !bytes.Equal(got, want) {
					t.Fatalf("chunk %d: read %d bytes, mismatch", chunk, len(got))
				}
			}
			// A huge count is clamped, not an allocation of 4 GiB.
			if st, data, _ := c.read(big, 0, 0xffffffff); st != nfsOK || len(data) != len(want) {
				t.Fatalf("READ huge count = %d, %d bytes", st, len(data))
			}

			if st, _, _ := c.read(root, 0, 10); st != nfsErrIsDir {
				t.Fatalf("READ dir = %d", st)
			}
			if st, _, _ := c.read(encodeFH(31337), 0, 10); st != nfsErrStale {
				t.Fatalf("READ stale = %d", st)
			}
		})
	}
}

func TestReaddir(t *testing.T) {
	c := dial(t, start(t, linkFS{testMap()}, Options{}))
	root := c.root()

	ents, pages := c.listAll(root, false, 0, 65536)
	got := names(ents)
	want := []string{".", "..", "big.bin", "dir", "dirlink", "empty", "hello.txt", "link", "many", "run.sh"}
	if fmt.Sprint(got) != fmt.Sprint(want) || pages != 1 {
		t.Fatalf("READDIR / = %v in %d pages, want %v", got, pages, want)
	}
	if ents[0].fileid != rootID || ents[1].fileid != rootID {
		t.Fatalf(". / .. fileids %d %d", ents[0].fileid, ents[1].fileid)
	}
	_, _, ha := c.lookup(root, "hello.txt")
	for _, e := range ents {
		if e.name == "hello.txt" && e.fileid != ha.fileid {
			t.Fatalf("READDIR fileid %d, GETATTR fileid %d", e.fileid, ha.fileid)
		}
	}

	if ents, _ := c.listAll(c.walk(root, "empty"), false, 0, 4096); fmt.Sprint(names(ents)) != "[. ..]" {
		t.Fatalf("READDIR empty = %v", names(ents))
	}

	many := c.walk(root, "many")
	full, pages := c.listAll(many, false, 0, 1<<20)
	if len(full) != manyFiles+2 || pages != 1 {
		t.Fatalf("READDIR many: %d entries in %d pages", len(full), pages)
	}
	small, pages := c.listAll(many, false, 0, 512)
	if fmt.Sprint(names(small)) != fmt.Sprint(names(full)) {
		t.Fatalf("paged listing differs")
	}
	if pages < 10 {
		t.Fatalf("512-byte pages: only %d pages", pages)
	}
	for i, e := range small {
		if e.fileid != full[i].fileid {
			t.Fatalf("fileid of %q changed between listings", e.name)
		}
	}

	// A cookie past the end is an empty, final page.
	if st, ents, eof := c.readdir(many, 100000, 4096); st != nfsOK || len(ents) != 0 || !eof {
		t.Fatalf("READDIR past end = %d %d %v", st, len(ents), eof)
	}
	// Too small for even one entry.
	if st, _, _ := c.readdir(many, 0, 100); st != nfsErrTooSmall {
		t.Fatalf("READDIR count 100 = %d, want TOOSMALL", st)
	}
	if st, _, _ := c.readdir(c.walk(root, "hello.txt"), 0, 4096); st != nfsErrNotDir {
		t.Fatalf("READDIR file = %d", st)
	}
}

func TestReaddirPlus(t *testing.T) {
	m := testMap()
	c := dial(t, start(t, linkFS{m}, Options{}))
	root := c.root()

	ents, _ := c.listAll(root, true, 65536, 65536)
	byName := map[string]dirEnt{}
	for _, e := range ents {
		if e.attr == nil || e.fh == nil {
			t.Fatalf("entry %q lacks attributes or handle", e.name)
		}
		if e.attr.fileid != e.fileid {
			t.Fatalf("entry %q: fileid %d, attr fileid %d", e.name, e.fileid, e.attr.fileid)
		}
		byName[e.name] = e
	}
	if !bytes.Equal(byName["."].fh, root) || !bytes.Equal(byName[".."].fh, root) {
		t.Fatalf(". / .. handles wrong")
	}
	if byName["link"].attr.typ != nf3Lnk || byName["dir"].attr.typ != nf3Dir || byName["hello.txt"].attr.typ != nf3Reg {
		t.Fatalf("entry types wrong")
	}
	// The handles work.
	if st, data, _ := c.read(byName["hello.txt"].fh, 0, 100); st != nfsOK || string(data) != helloData {
		t.Fatalf("READ via READDIRPLUS handle = %d %q", st, data)
	}
	if _, fh, _ := c.lookup(root, "hello.txt"); !bytes.Equal(fh, byName["hello.txt"].fh) {
		t.Fatalf("LOOKUP and READDIRPLUS handles differ")
	}

	// Paged through many: every handle reads its own file.
	many := c.walk(root, "many")
	for _, sz := range []struct{ dir, max uint32 }{{1 << 20, 1 << 20}, {0, 1024}, {128, 65536}, {4096, 2048}} {
		ents, pages := c.listAll(many, true, sz.dir, sz.max)
		if len(ents) != manyFiles+2 {
			t.Fatalf("dircount %d maxcount %d: %d entries", sz.dir, sz.max, len(ents))
		}
		if sz.max <= 2048 && pages < 10 {
			t.Fatalf("maxcount %d: only %d pages", sz.max, pages)
		}
		if sz.dir == 128 && pages < 30 {
			t.Fatalf("dircount 128 not honoured: %d pages", pages)
		}
		for i, e := range ents[2:] {
			name := fmt.Sprintf("f%03d.txt", i)
			if e.name != name {
				t.Fatalf("entry %d = %q, want %q", i, e.name, name)
			}
			if i%37 != 0 {
				continue
			}
			if st, data, eof := c.read(e.fh, 0, 100); st != nfsOK || string(data) != fmt.Sprint(i) || !eof {
				t.Fatalf("READ %s via handle = %d %q", name, st, data)
			}
		}
	}
	if st, _, _ := c.readdirplus(many, 0, 4096, 200); st != nfsErrTooSmall {
		t.Fatalf("READDIRPLUS maxcount 200 = %d, want TOOSMALL", st)
	}
}

func (c *client) readlink(fh []byte) (uint32, string) {
	c.t.Helper()
	r := c.ok(progNFS, 3, procReadlink, fhArg(fh))
	st := r.u32()
	readPostOp(r)
	var target string
	if st == nfsOK {
		target = r.str(4096)
	}
	done(c.t, r)
	return st, target
}

func TestReadlink(t *testing.T) {
	for _, tc := range []struct {
		name string
		fsys fs.FS
	}{
		{"ReadLinkFS", linkFS{testMap()}},
		{"MapFS", testMap()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := dial(t, start(t, tc.fsys, Options{}))
			root := c.root()
			if st, target := c.readlink(c.walk(root, "link")); st != nfsOK || target != "hello.txt" {
				t.Fatalf("READLINK link = %d %q", st, target)
			}
			if st, target := c.readlink(c.walk(root, "dirlink")); st != nfsOK || target != "dir" {
				t.Fatalf("READLINK dirlink = %d %q", st, target)
			}
			if st, _ := c.readlink(c.walk(root, "hello.txt")); st != nfsErrInval {
				t.Fatalf("READLINK regular file = %d", st)
			}
			if st, _, _ := c.read(c.walk(root, "link"), 0, 10); st != nfsErrInval {
				t.Fatalf("READ symlink = %d", st)
			}
		})
	}
	t.Run("LstatOnly", func(t *testing.T) {
		c := dial(t, start(t, lstatOnlyFS{testMap()}, Options{}))
		if st, _ := c.readlink(c.walk(c.root(), "link")); st != nfsErrNotSupp {
			t.Fatalf("READLINK without ReadLink = %d, want NOTSUPP", st)
		}
	})
	t.Run("PlainFS", func(t *testing.T) {
		// Without Lstat a link is its target: a regular file.
		c := dial(t, start(t, openOnlyFS{testMap()}, Options{}))
		root := c.root()
		if st, _, a := c.lookup(root, "link"); st != nfsOK || a.typ != nf3Reg {
			t.Fatalf("LOOKUP link on plain FS = %d %+v", st, a)
		}
		if st, _ := c.readlink(c.walk(root, "link")); st != nfsErrInval {
			t.Fatalf("READLINK on plain FS = %d", st)
		}
	})
}

func TestReadOnlyProcedures(t *testing.T) {
	c := dial(t, start(t, linkFS{testMap()}, Options{}))
	root := c.root()
	hello := c.walk(root, "hello.txt")

	sattrNone := func(w *xdrWriter) {
		for range 6 { // mode, uid, gid, size, atime, mtime: don't set
			w.u32(0)
		}
	}
	args := func(fh []byte, rest func(w *xdrWriter)) []byte {
		var w xdrWriter
		w.opaque(fh)
		if rest != nil {
			rest(&w)
		}
		return w.b
	}
	for _, tc := range []struct {
		name string
		proc uint32
		args []byte
		obj  bool // post-op attributes of the first handle expected
	}{
		{"SETATTR", procSetattr, args(hello, func(w *xdrWriter) { sattrNone(w); w.u32(0) }), true},
		{"WRITE", procWrite, args(hello, func(w *xdrWriter) { w.u64(0); w.u32(3); w.u32(0); w.opaque([]byte("abc")) }), true},
		{"CREATE", procCreate, args(root, func(w *xdrWriter) { w.str("new"); w.u32(0); sattrNone(w) }), true},
		{"MKDIR", procMkdir, args(root, func(w *xdrWriter) { w.str("d"); sattrNone(w) }), true},
		{"SYMLINK", procSymlink, args(root, func(w *xdrWriter) { w.str("s"); sattrNone(w); w.str("t") }), true},
		{"MKNOD", procMknod, args(root, func(w *xdrWriter) { w.str("n"); w.u32(nf3Fifo); sattrNone(w) }), true},
		{"REMOVE", procRemove, args(root, func(w *xdrWriter) { w.str("hello.txt") }), true},
		{"RMDIR", procRmdir, args(root, func(w *xdrWriter) { w.str("dir") }), true},
		{"RENAME", procRename, args(root, func(w *xdrWriter) { w.str("a"); w.opaque(root); w.str("b") }), true},
		{"LINK", procLink, args(hello, func(w *xdrWriter) { w.opaque(root); w.str("l") }), true},
		{"COMMIT", procCommit, args(hello, func(w *xdrWriter) { w.u64(0); w.u32(0) }), true},
		{"WRITE stale", procWrite, args(encodeFH(5555555), func(w *xdrWriter) { w.u64(0); w.u32(0); w.u32(0); w.opaque(nil) }), false},
	} {
		r := c.ok(progNFS, 3, tc.proc, tc.args)
		if st := r.u32(); st != nfsErrROFS {
			t.Fatalf("%s = %d, want ROFS", tc.name, st)
		}
		var a *attr
		switch tc.proc {
		case procRename:
			a = readWcc(t, r)
			if readWcc(t, r) != nil {
				t.Fatalf("RENAME todir attributes")
			}
		case procLink:
			a = readPostOp(r)
			readWcc(t, r)
		default:
			a = readWcc(t, r)
		}
		done(t, r)
		if (a != nil) != tc.obj {
			t.Fatalf("%s: post-op attributes present=%v, want %v", tc.name, a != nil, tc.obj)
		}
	}
	// Nothing changed.
	if st, data, _ := c.read(hello, 0, 100); st != nfsOK || string(data) != helloData {
		t.Fatalf("hello.txt changed: %d %q", st, data)
	}
}

func TestRPCErrors(t *testing.T) {
	addr := start(t, testMap(), Options{})
	c := dial(t, addr)

	if rep := c.call(200000, 1, 0, nil); rep.replyStat != msgAccepted || rep.acceptStat != acceptProgUnavail {
		t.Fatalf("unknown program: %+v", rep)
	}
	for _, p := range []struct{ prog, vers uint32 }{{progNFS, 2}, {progNFS, 4}, {progMount, 1}} {
		rep := c.call(p.prog, p.vers, 0, nil)
		if rep.acceptStat != acceptProgMismatch || rep.low != 3 || rep.high != 3 {
			t.Fatalf("prog %d vers %d: %+v", p.prog, p.vers, rep)
		}
		done(t, rep.body)
	}
	if rep := c.call(progPortmap, 3, 0, nil); rep.acceptStat != acceptProgMismatch || rep.low != 2 || rep.high != 2 {
		t.Fatalf("portmap v3: %+v", rep)
	}
	for _, p := range []struct{ prog, proc uint32 }{{progNFS, 22}, {progNFS, 1000}, {progMount, 6}, {progPortmap, 9}} {
		if rep := c.call(p.prog, 3-boolU32(p.prog == progPortmap), p.proc, nil); rep.acceptStat != acceptProcUnavail {
			t.Fatalf("prog %d proc %d: %+v", p.prog, p.proc, rep)
		}
	}
	// Garbage arguments.
	if rep := c.call(progNFS, 3, procGetattr, nil); rep.acceptStat != acceptGarbageArgs {
		t.Fatalf("GETATTR without args: %+v", rep)
	}
	var w xdrWriter
	w.opaque(make([]byte, 65))
	w.str("x")
	if rep := c.call(progNFS, 3, procLookup, w.b); rep.acceptStat != acceptGarbageArgs {
		t.Fatalf("65-byte handle: %+v", rep)
	}
	if rep := c.call(progMount, 3, mountMnt, []byte{0xff, 0xff, 0xff, 0xff}); rep.acceptStat != acceptGarbageArgs {
		t.Fatalf("MNT huge path length: %+v", rep)
	}

	// RPC version 3.
	c.xid++
	c.c.Write(frame(callMsg(c.xid, 3, progNFS, 3, 0, authNone, nil, nil)))
	if rep := c.recv(); rep.replyStat != msgDenied || rep.rejectStat != rejectRPCMismatch || rep.low != 2 || rep.high != 2 {
		t.Fatalf("rpcvers 3: %+v", rep)
	}

	// Credentials.
	c.credFlavor, c.credBody = authNone, nil
	done(t, c.ok(progNFS, 3, procNull, nil))
	c.credFlavor, c.credBody = 6, []byte{1, 2, 3, 4} // RPCSEC_GSS
	if rep := c.call(progNFS, 3, procNull, nil); rep.replyStat != msgDenied || rep.rejectStat != rejectAuthError || rep.authStat != authBadCred {
		t.Fatalf("RPCSEC_GSS: %+v", rep)
	}
	var cred xdrWriter
	cred.u32(1)
	cred.str("h")
	cred.u32(0)
	cred.u32(0)
	cred.u32(17) // more than 16 gids
	c.credFlavor, c.credBody = authSys, cred.b
	if rep := c.call(progNFS, 3, procNull, nil); rep.replyStat != msgDenied || rep.authStat != authBadCred {
		t.Fatalf("malformed AUTH_SYS: %+v", rep)
	}
	c.credFlavor, c.credBody = authSys, authSysBody()

	// A REPLY sent to the server is ignored; the next call is answered.
	var stray xdrWriter
	stray.u32(0xdead)
	stray.u32(rpcReply)
	c.c.Write(frame(stray.b))
	done(t, c.ok(progNFS, 3, procNull, nil))

	// The connection survived all of that.
	if st, _ := c.getattr(c.root()); st != nfsOK {
		t.Fatalf("GETATTR after errors = %d", st)
	}
}

func boolU32(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

func TestPortmap(t *testing.T) {
	addr := start(t, testMap(), Options{})
	_, portStr, _ := net.SplitHostPort(addr)
	var port uint32
	fmt.Sscan(portStr, &port)
	c := dial(t, addr)
	done(t, c.ok(progPortmap, 2, pmapNull, nil))
	getport := func(prog, vers, prot uint32) uint32 {
		var w xdrWriter
		w.u32(prog)
		w.u32(vers)
		w.u32(prot)
		w.u32(0)
		r := c.ok(progPortmap, 2, pmapGetport, w.b)
		p := r.u32()
		done(t, r)
		return p
	}
	if p := getport(progNFS, 3, ipprotoTCP); p != port {
		t.Fatalf("GETPORT NFS = %d, want %d", p, port)
	}
	if p := getport(progMount, 3, ipprotoTCP); p != port {
		t.Fatalf("GETPORT MOUNT = %d", p)
	}
	if p := getport(progMount, 3, 17); p != 0 {
		t.Fatalf("GETPORT MOUNT/UDP = %d", p)
	}
	if p := getport(100021, 4, ipprotoTCP); p != 0 {
		t.Fatalf("GETPORT NLM = %d", p)
	}
	r := c.ok(progPortmap, 2, pmapDump, nil)
	n := 0
	for r.boolean() {
		r.u32()
		r.u32()
		if r.u32() != ipprotoTCP || r.u32() != port {
			t.Fatalf("DUMP mapping wrong")
		}
		n++
	}
	done(t, r)
	if n != 3 {
		t.Fatalf("DUMP %d mappings", n)
	}
}

func TestRecordMarking(t *testing.T) {
	addr := start(t, testMap(), Options{})

	t.Run("Fragments", func(t *testing.T) {
		c := dial(t, addr)
		var w xdrWriter
		w.str("/")
		msg := callMsg(77, 2, progMount, 3, mountMnt, authSys, authSysBody(), w.b)
		var out []byte
		for i, part := range [][]byte{msg[:5], msg[5:5], msg[5:17], msg[17:]} {
			h := uint32(len(part))
			if i == 3 {
				h |= 0x80000000
			}
			out = binary.BigEndian.AppendUint32(out, h)
			out = append(out, part...)
		}
		// Byte at a time, to exercise reassembly across reads.
		for i := range out {
			if _, err := c.c.Write(out[i : i+1]); err != nil {
				t.Fatal(err)
			}
		}
		rep := c.recv()
		if rep.xid != 77 || rep.acceptStat != acceptSuccess || rep.body.u32() != mnt3OK {
			t.Fatalf("fragmented MNT: %+v", rep)
		}
	})

	t.Run("Pipelined", func(t *testing.T) {
		c := dial(t, addr)
		root := c.root()
		var batch []byte
		want := map[uint32]bool{}
		for i := range 40 {
			xid := uint32(5000 + i)
			want[xid] = true
			batch = append(batch, frame(callMsg(xid, 2, progNFS, 3, procGetattr, authNone, nil, fhArg(root)))...)
		}
		if _, err := c.c.Write(batch); err != nil {
			t.Fatal(err)
		}
		for range 40 {
			rep := c.recv()
			if !want[rep.xid] || rep.body.u32() != nfsOK {
				t.Fatalf("pipelined reply %+v", rep)
			}
			delete(want, rep.xid)
		}
	})

	oversize := func(t *testing.T, data []byte) {
		c := dial(t, addr)
		if _, err := c.c.Write(data); err != nil {
			t.Fatal(err)
		}
		c.c.SetReadDeadline(time.Now().Add(10 * time.Second))
		if n, err := c.c.Read(make([]byte, 1)); err == nil {
			t.Fatalf("connection still open after oversize record (%d bytes read)", n)
		} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
			t.Fatalf("connection not closed after oversize record")
		}
	}
	t.Run("OversizeFragment", func(t *testing.T) {
		oversize(t, binary.BigEndian.AppendUint32(nil, 0x7fffffff))
	})
	t.Run("OversizeSum", func(t *testing.T) {
		d := binary.BigEndian.AppendUint32(nil, 16)
		d = append(d, make([]byte, 16)...)
		d = binary.BigEndian.AppendUint32(d, 0x80000000|uint32(maxMessage-8))
		oversize(t, d)
	})
}

func TestConcurrentClients(t *testing.T) {
	addr := start(t, linkFS{testMap()}, Options{})
	want := bigData()
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := net.Dial("tcp", addr)
			if err != nil {
				errs <- err
				return
			}
			defer c.Close()
			// Each goroutine drives its own client, reporting through errs
			// rather than t.Fatal (not allowed off the test goroutine).
			sub := &collectTB{TB: t}
			cl := &client{t: sub, c: c, br: bufio.NewReader(c), xid: uint32(i) << 20, credFlavor: authSys, credBody: authSysBody()}
			defer func() {
				if r := recover(); r != nil && r != errStop {
					panic(r)
				}
				if sub.err != nil {
					errs <- sub.err
				}
			}()
			root := cl.root()
			for j := range 6 {
				switch (i + j) % 3 {
				case 0:
					if got := cl.readFile(cl.walk(root, "big.bin"), 16384+uint32(j)); !bytes.Equal(got, want) {
						errs <- fmt.Errorf("client %d: big.bin mismatch", i)
						return
					}
				case 1:
					if ents, _ := cl.listAll(cl.walk(root, "many"), true, 0, 4096); len(ents) != manyFiles+2 {
						errs <- fmt.Errorf("client %d: %d entries", i, len(ents))
						return
					}
				case 2:
					sub := cl.walk(root, "dir", "sub")
					if st, fh, _ := cl.lookup(sub, ".."); st != nfsOK || cl.readFile(cl.walk(fh, "a.txt"), 10)[0] != 'A' {
						errs <- fmt.Errorf("client %d: lookup ..", i)
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// collectTB lets client helpers run off the test goroutine: Fatalf records
// the error and unwinds that goroutine with a panic the goroutine recovers.
type collectTB struct {
	testing.TB
	err error
}

var errStop = errors.New("stop")

func (c *collectTB) Helper() {}
func (c *collectTB) Fatalf(format string, args ...any) {
	c.err = fmt.Errorf(format, args...)
	panic(errStop)
}
func (c *collectTB) Fatal(args ...any) {
	c.err = errors.New(fmt.Sprint(args...))
	panic(errStop)
}

func TestCancel(t *testing.T) {
	base := runtime.NumGoroutine()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- NewServer(testMap(), Options{}).Serve(ctx, ln) }()

	var clients []*client
	for range 4 {
		c := dial(t, ln.Addr().String())
		c.root()
		clients = append(clients, c)
	}
	// One client stops mid-record: the server is blocked reading it.
	clients[0].c.Write([]byte{0x80, 0, 0, 100, 1, 2})
	// Another has pipelined calls nobody reads.
	for range 20 {
		clients[1].send(progNFS, 3, procNull, nil)
	}

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Serve = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Serve did not return after cancel")
	}
	for i, c := range clients {
		c.c.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, err := io.Copy(io.Discard, c.c)
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			t.Fatalf("client %d: connection not closed (%d bytes, %v)", i, n, err)
		}
	}
	if _, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second); err == nil {
		t.Fatalf("listener still accepting")
	}
	for _, c := range clients {
		c.c.Close()
	}
	// Every goroutine the server started has exited.
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > base {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			t.Fatalf("goroutines: %d, before %d\n%s", runtime.NumGoroutine(), base, buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestServeCancelledContext(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := NewServer(testMap(), Options{}).Serve(ctx, ln); !errors.Is(err, context.Canceled) {
		t.Fatalf("Serve = %v", err)
	}
	if _, err := ln.Accept(); err == nil {
		t.Fatalf("listener not closed")
	}
}

func TestServeGoOption(t *testing.T) {
	var mu sync.Mutex
	started := 0
	addr := start(t, testMap(), Options{Go: func(fn func()) {
		mu.Lock()
		started++
		mu.Unlock()
		go fn()
	}})
	c := dial(t, addr)
	c.root()
	mu.Lock()
	defer mu.Unlock()
	if started < 3 { // watcher, connection, call
		t.Fatalf("Options.Go used %d times", started)
	}
}

// ---- pure logic ----

func TestXDR(t *testing.T) {
	var w xdrWriter
	w.u32(0x01020304)
	w.u64(0x05060708090a0b0c)
	w.boolean(true)
	w.str("abcde")
	w.opaque([]byte{9})
	w.opaque(nil)
	want := []byte{
		1, 2, 3, 4,
		5, 6, 7, 8, 9, 10, 11, 12,
		0, 0, 0, 1,
		0, 0, 0, 5, 'a', 'b', 'c', 'd', 'e', 0, 0, 0,
		0, 0, 0, 1, 9, 0, 0, 0,
		0, 0, 0, 0,
	}
	if !bytes.Equal(w.b, want) {
		t.Fatalf("encoded %x\nwant    %x", w.b, want)
	}
	r := &xdrReader{b: w.b}
	if r.u32() != 0x01020304 || r.u64() != 0x05060708090a0b0c || !r.boolean() || r.str(10) != "abcde" ||
		!bytes.Equal(r.opaque(10), []byte{9}) || len(r.opaque(10)) != 0 {
		t.Fatalf("decode mismatch")
	}
	done(t, r)

	for _, bad := range [][]byte{
		{0, 0, 0, 5, 'a'},         // short opaque
		{0, 0, 0, 1, 'a'},         // missing padding
		{0x7f, 0xff, 0xff, 0xff},  // length over max
		{0, 0, 0, 20, 1, 2, 3, 4}, // length over buffer
	} {
		r := &xdrReader{b: bad}
		r.opaque(10)
		if r.err == nil {
			t.Errorf("opaque(%x) decoded", bad)
		}
		if r.u32() != 0 {
			t.Errorf("read after error returned data")
		}
	}
	r = &xdrReader{b: []byte{0, 0, 0, 2}}
	r.boolean()
	if r.err == nil {
		t.Fatalf("bool 2 accepted")
	}
	for n, p := range map[int]int{0: 0, 1: 3, 2: 2, 3: 1, 4: 0, 5: 3} {
		if pad(n) != p {
			t.Errorf("pad(%d) = %d", n, pad(n))
		}
	}
}

func TestFattrSize(t *testing.T) {
	s := NewServer(testMap(), Options{})
	info, err := fs.Stat(testMap(), "hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	var w xdrWriter
	s.fattr(&w, node{id: 5, path: "hello.txt", info: info})
	if len(w.b) != fattrSize {
		t.Fatalf("fattr3 is %d bytes, want %d", len(w.b), fattrSize)
	}
}

func TestPaths(t *testing.T) {
	for p, want := range map[string]string{".": ".", "a": ".", "a/b": "a", "a/b/c": "a/b"} {
		if got := parentPath(p); got != want {
			t.Errorf("parentPath(%q) = %q, want %q", p, got, want)
		}
	}
	if joinPath(".", "x") != "x" || joinPath("a/b", "x") != "a/b/x" {
		t.Fatalf("joinPath")
	}
	s := NewServer(testMap(), Options{ExportPath: "/e"})
	for dp, want := range map[string]string{"/e": ".", "/e/": ".", "/e/a/b": "a/b", "e/a": "a", "/e/../e/a": "a"} {
		got, ok := s.exportRel(dp)
		if !ok || got != want {
			t.Errorf("exportRel(%q) = %q %v, want %q", dp, got, ok, want)
		}
	}
	for _, dp := range []string{"/", "/f", "/ee"} {
		if _, ok := s.exportRel(dp); ok {
			t.Errorf("exportRel(%q) accepted", dp)
		}
	}
}

func TestHandlesConcurrent(t *testing.T) {
	h := newHandles()
	var wg sync.WaitGroup
	ids := make([][]uint64, 8)
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				ids[g] = append(ids[g], h.id(fmt.Sprintf("d/%d", i)))
			}
		}()
	}
	wg.Wait()
	for g := 1; g < 8; g++ {
		if fmt.Sprint(ids[g]) != fmt.Sprint(ids[0]) {
			t.Fatalf("goroutine %d got different IDs", g)
		}
	}
	seen := map[uint64]bool{rootID: true}
	for i, id := range ids[0] {
		if seen[id] {
			t.Fatalf("ID %d reused", id)
		}
		seen[id] = true
		if p, ok := h.path(id); !ok || p != fmt.Sprintf("d/%d", i) {
			t.Fatalf("path(%d) = %q", id, p)
		}
	}
}
