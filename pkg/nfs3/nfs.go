package nfs3

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"time"
)

// NFS v3 procedures (RFC 1813 §3.3).
const (
	procNull        = 0
	procGetattr     = 1
	procSetattr     = 2
	procLookup      = 3
	procAccess      = 4
	procReadlink    = 5
	procRead        = 6
	procWrite       = 7
	procCreate      = 8
	procMkdir       = 9
	procSymlink     = 10
	procMknod       = 11
	procRemove      = 12
	procRmdir       = 13
	procRename      = 14
	procLink        = 15
	procReaddir     = 16
	procReaddirplus = 17
	procFsstat      = 18
	procFsinfo      = 19
	procPathconf    = 20
	procCommit      = 21
)

// nfsstat3.
const (
	nfsOK           = 0
	nfsErrPerm      = 1
	nfsErrNoEnt     = 2
	nfsErrIO        = 5
	nfsErrAcces     = 13
	nfsErrNotDir    = 20
	nfsErrIsDir     = 21
	nfsErrInval     = 22
	nfsErrROFS      = 30
	nfsErrNameLong  = 63
	nfsErrStale     = 70
	nfsErrBadHandle = 10001
	nfsErrNotSupp   = 10004
	nfsErrTooSmall  = 10005
)

// ftype3.
const (
	nf3Reg  = 1
	nf3Dir  = 2
	nf3Blk  = 3
	nf3Chr  = 4
	nf3Lnk  = 5
	nf3Sock = 6
	nf3Fifo = 7
)

// ACCESS bits.
const (
	accessRead    = 0x01
	accessLookup  = 0x02
	accessModify  = 0x04
	accessExtend  = 0x08
	accessDelete  = 0x10
	accessExecute = 0x20
)

// FSINFO.
const (
	rtmax      = 65536
	rtmult     = 4096
	dtpref     = 65536
	fsfLink    = 0x01
	fsfSymlink = 0x02
	fsfHomo    = 0x08
	fsfSetTime = 0x10
)

const (
	nfsFHMax   = 64      // nfs_fh3 is opaque<NFS3_FHSIZE=64>
	nameMax    = 255     // longest name we report and accept
	nameXDRMax = 4096    // longest name we decode before NAMETOOLONG
	maxRead    = 1 << 20 // READ clamp; clients use rtmax
	maxDirRes  = 1 << 20 // READDIR(PLUS) reply clamp
	fattrSize  = 84
)

// node is a resolved file handle.
type node struct {
	id   uint64
	path string
	info fs.FileInfo
}

func (s *Server) nfsProc(proc uint32) handler {
	switch proc {
	case procNull:
		return func(context.Context, *call, *xdrReader, *xdrWriter) bool { return true }
	case procGetattr:
		return s.getattr
	case procLookup:
		return s.lookup
	case procAccess:
		return s.access
	case procReadlink:
		return s.readlink
	case procRead:
		return s.read
	case procReaddir:
		return func(ctx context.Context, c *call, r *xdrReader, w *xdrWriter) bool {
			return s.readdir(ctx, r, w, false)
		}
	case procReaddirplus:
		return func(ctx context.Context, c *call, r *xdrReader, w *xdrWriter) bool {
			return s.readdir(ctx, r, w, true)
		}
	case procFsstat:
		return s.fsstat
	case procFsinfo:
		return s.fsinfo
	case procPathconf:
		return s.pathconf
	case procSetattr, procWrite, procCreate, procMkdir, procSymlink, procMknod,
		procRemove, procRmdir, procRename, procLink, procCommit:
		return s.readOnly
	}
	return nil
}

// lstat describes p without following a final symlink when the file
// system can tell links apart.
func (s *Server) lstat(p string) (fs.FileInfo, error) {
	if _, ok := s.fsys.(fs.ReadLinkFS); ok {
		return fs.Lstat(s.fsys, p)
	}
	if l, ok := s.fsys.(interface {
		Lstat(string) (fs.FileInfo, error)
	}); ok {
		return l.Lstat(p)
	}
	return fs.Stat(s.fsys, p)
}

var errNoReadLink = errors.New("nfs3: file system cannot read links")

func (s *Server) readLinkTarget(p string) (string, error) {
	if l, ok := s.fsys.(interface {
		ReadLink(string) (string, error)
	}); ok {
		return l.ReadLink(p)
	}
	return "", errNoReadLink
}

// resolve decodes and looks up a file handle. ok is false if the
// arguments are garbage; otherwise st is the NFS status.
func (s *Server) resolveFH(r *xdrReader) (n node, st uint32, ok bool) {
	fh := r.opaque(nfsFHMax)
	if r.err != nil {
		return node{}, 0, false
	}
	n, st = s.resolve(fh)
	return n, st, true
}

func (s *Server) resolve(fh []byte) (node, uint32) {
	if len(fh) != fhSize {
		return node{}, nfsErrBadHandle
	}
	id := uint64(fh[0])<<56 | uint64(fh[1])<<48 | uint64(fh[2])<<40 | uint64(fh[3])<<32 |
		uint64(fh[4])<<24 | uint64(fh[5])<<16 | uint64(fh[6])<<8 | uint64(fh[7])
	p, ok := s.h.path(id)
	if !ok {
		return node{}, nfsErrStale
	}
	info, err := s.lstat(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return node{}, nfsErrStale
		}
		return node{}, errStatus(err)
	}
	return node{id: id, path: p, info: info}, nfsOK
}

func errStatus(err error) uint32 {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nfsErrNoEnt
	case errors.Is(err, fs.ErrPermission):
		return nfsErrAcces
	case errors.Is(err, fs.ErrInvalid):
		return nfsErrInval
	}
	return nfsErrIO
}

func ftype(m fs.FileMode) uint32 {
	switch {
	case m.IsDir():
		return nf3Dir
	case m&fs.ModeSymlink != 0:
		return nf3Lnk
	case m&fs.ModeNamedPipe != 0:
		return nf3Fifo
	case m&fs.ModeSocket != 0:
		return nf3Sock
	case m&fs.ModeCharDevice != 0:
		return nf3Chr
	case m&fs.ModeDevice != 0:
		return nf3Blk
	}
	return nf3Reg
}

func nfsTime(w *xdrWriter, t time.Time) {
	sec := t.Unix()
	nsec := uint32(t.Nanosecond())
	switch {
	case sec < 0:
		sec, nsec = 0, 0
	case sec > math.MaxUint32:
		sec, nsec = math.MaxUint32, 999999999
	}
	w.u32(uint32(sec))
	w.u32(nsec)
}

// fattr writes fattr3 (84 bytes).
func (s *Server) fattr(w *xdrWriter, n node) {
	m := n.info.Mode()
	typ := ftype(m)
	perm := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		perm |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		perm |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		perm |= 0o1000
	}
	if perm&0o777 == 0 {
		// Some file systems (fstest.MapFS, archives) leave the mode at
		// zero; that would make the file unreadable to every client.
		if typ == nf3Dir {
			perm |= 0o555
		} else {
			perm |= 0o444
		}
	}
	nlink := uint32(1)
	if typ == nf3Dir {
		nlink = 2
	}
	size := uint64(0)
	if sz := n.info.Size(); sz > 0 {
		size = uint64(sz)
	}
	mt := n.info.ModTime()
	w.u32(typ)
	w.u32(perm)
	w.u32(nlink)
	w.u32(s.uid)
	w.u32(s.gid)
	w.u64(size)
	w.u64((size + 4095) &^ 4095) // used
	w.u32(0)                     // rdev specdata1
	w.u32(0)                     // rdev specdata2
	w.u64(s.fsid)
	w.u64(n.id)    // fileid
	nfsTime(w, mt) // atime
	nfsTime(w, mt) // mtime
	nfsTime(w, mt) // ctime
}

// postOp writes post_op_attr.
func (s *Server) postOp(w *xdrWriter, n *node) {
	if n == nil || n.info == nil {
		w.boolean(false)
		return
	}
	w.boolean(true)
	s.fattr(w, *n)
}

// wcc writes wcc_data: no pre_op_attr, post_op_attr of n.
func (s *Server) wcc(w *xdrWriter, n *node) {
	w.boolean(false)
	s.postOp(w, n)
}

func (s *Server) getattr(_ context.Context, _ *call, r *xdrReader, w *xdrWriter) bool {
	n, st, ok := s.resolveFH(r)
	if !ok {
		return false
	}
	w.u32(st)
	if st == nfsOK {
		s.fattr(w, n)
	}
	return true
}

func (s *Server) lookup(_ context.Context, _ *call, r *xdrReader, w *xdrWriter) bool {
	fh := r.opaque(nfsFHMax)
	name := r.str(nameXDRMax)
	if r.err != nil {
		return false
	}
	dir, st := s.resolve(fh)
	if st != nfsOK {
		w.u32(st)
		s.postOp(w, nil)
		return true
	}
	fail := func(st uint32) bool {
		w.u32(st)
		s.postOp(w, &dir)
		return true
	}
	if !dir.info.IsDir() {
		return fail(nfsErrNotDir)
	}
	if len(name) > nameMax {
		return fail(nfsErrNameLong)
	}
	var p string
	switch name {
	case ".":
		p = dir.path
	case "..":
		p = parentPath(dir.path)
	default:
		p = joinPath(dir.path, name)
		if !fs.ValidPath(p) || name == "" || containsSlash(name) {
			return fail(nfsErrNoEnt)
		}
	}
	info, err := s.lstat(p)
	if err != nil {
		return fail(errStatus(err))
	}
	obj := node{id: s.h.id(p), path: p, info: info}
	w.u32(nfsOK)
	w.opaque(encodeFH(obj.id))
	s.postOp(w, &obj)
	s.postOp(w, &dir)
	return true
}

func containsSlash(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '/' || s[i] == 0 {
			return true
		}
	}
	return false
}

func (s *Server) access(_ context.Context, _ *call, r *xdrReader, w *xdrWriter) bool {
	fh := r.opaque(nfsFHMax)
	want := r.u32()
	if r.err != nil {
		return false
	}
	n, st := s.resolve(fh)
	if st != nfsOK {
		w.u32(st)
		s.postOp(w, nil)
		return true
	}
	// Read-only: never MODIFY, EXTEND or DELETE. Directories may be read
	// and searched; files may be read, and executed when an x bit is set.
	grant := uint32(accessRead)
	if n.info.IsDir() {
		grant |= accessLookup | accessExecute
	} else if n.info.Mode().Perm()&0o111 != 0 {
		grant |= accessExecute
	}
	w.u32(nfsOK)
	s.postOp(w, &n)
	w.u32(want & grant)
	return true
}

func (s *Server) readlink(_ context.Context, _ *call, r *xdrReader, w *xdrWriter) bool {
	n, st, ok := s.resolveFH(r)
	if !ok {
		return false
	}
	if st != nfsOK {
		w.u32(st)
		s.postOp(w, nil)
		return true
	}
	if n.info.Mode()&fs.ModeSymlink == 0 {
		w.u32(nfsErrInval)
		s.postOp(w, &n)
		return true
	}
	target, err := s.readLinkTarget(n.path)
	if err != nil {
		st := errStatus(err)
		if errors.Is(err, errNoReadLink) {
			st = nfsErrNotSupp
		}
		w.u32(st)
		s.postOp(w, &n)
		return true
	}
	w.u32(nfsOK)
	s.postOp(w, &n)
	w.str(target)
	return true
}

func (s *Server) read(ctx context.Context, _ *call, r *xdrReader, w *xdrWriter) bool {
	fh := r.opaque(nfsFHMax)
	off := r.u64()
	count := r.u32()
	if r.err != nil {
		return false
	}
	n, st := s.resolve(fh)
	if st != nfsOK {
		w.u32(st)
		s.postOp(w, nil)
		return true
	}
	if n.info.IsDir() {
		w.u32(nfsErrIsDir)
		s.postOp(w, &n)
		return true
	}
	if !n.info.Mode().IsRegular() {
		w.u32(nfsErrInval)
		s.postOp(w, &n)
		return true
	}
	if count > maxRead {
		count = maxRead
	}
	data, eof, err := s.readAt(ctx, n, off, int(count))
	if err != nil {
		w.u32(errStatus(err))
		s.postOp(w, &n)
		return true
	}
	w.u32(nfsOK)
	s.postOp(w, &n)
	w.u32(uint32(len(data)))
	w.boolean(eof)
	w.opaque(data)
	return true
}

// readAt reads up to count bytes at off. eof is true when the data ends
// at or past the end of the file.
func (s *Server) readAt(ctx context.Context, n node, off uint64, count int) ([]byte, bool, error) {
	size := uint64(max(n.info.Size(), 0))
	if off >= size || off > math.MaxInt64 {
		return nil, true, nil
	}
	if rem := size - off; uint64(count) > rem {
		count = int(rem)
	}
	f, err := s.fsys.Open(n.path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	buf := make([]byte, count)
	var got int
	switch rf := f.(type) {
	case io.ReaderAt:
		got, err = rf.ReadAt(buf, int64(off))
	case io.Seeker:
		if _, err = rf.Seek(int64(off), io.SeekStart); err == nil {
			got, err = io.ReadFull(f, buf)
		}
	default:
		if _, err = io.CopyN(io.Discard, f, int64(off)); err == nil {
			got, err = io.ReadFull(f, buf)
		}
	}
	short := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
	if err != nil && !short {
		return nil, false, err
	}
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	return buf[:got], short || off+uint64(got) >= size, nil
}

// readdir answers READDIR and READDIRPLUS. Cookies index a virtual list:
// "." has cookie 1, ".." cookie 2, the i-th entry cookie i+3; a request
// with cookie c resumes at index c.
func (s *Server) readdir(ctx context.Context, r *xdrReader, w *xdrWriter, plus bool) bool {
	fh := r.opaque(nfsFHMax)
	cookie := r.u64()
	r.fixed(8) // cookieverf: we always issue zero and ignore it
	dircount := uint32(0)
	if plus {
		dircount = r.u32()
	}
	maxcount := r.u32()
	if r.err != nil {
		return false
	}
	dir, st := s.resolve(fh)
	if st != nfsOK {
		w.u32(st)
		s.postOp(w, nil)
		return true
	}
	fail := func(st uint32) bool {
		w.u32(st)
		s.postOp(w, &dir)
		return true
	}
	if !dir.info.IsDir() {
		return fail(nfsErrNotDir)
	}
	ents, err := s.dirs.get(dir.id, cookie == 0, func() ([]fs.DirEntry, error) {
		return fs.ReadDir(s.fsys, dir.path)
	})
	if err != nil {
		return fail(errStatus(err))
	}
	if maxcount > maxDirRes {
		maxcount = maxDirRes
	}

	start := len(w.b)
	w.u32(nfsOK)
	s.postOp(w, &dir)
	w.fixed(make([]byte, 8)) // cookieverf

	total := uint64(len(ents)) + 2
	var e xdrWriter
	dirBytes := uint32(0)
	emitted := 0
	idx := cookie
	for ; idx < total; idx++ {
		if ctx.Err() != nil {
			return true // reply is dropped
		}
		var name, p string
		var info fs.FileInfo
		switch idx {
		case 0:
			name, p, info = ".", dir.path, dir.info
		case 1:
			name, p = "..", parentPath(dir.path)
			if plus {
				info, _ = s.lstat(p)
			}
		default:
			d := ents[idx-2]
			name, p = d.Name(), joinPath(dir.path, d.Name())
			if plus {
				info, _ = d.Info()
			}
		}
		id := s.h.id(p)
		e.b = e.b[:0]
		e.boolean(true)
		e.u64(id)
		e.str(name)
		e.u64(idx + 1)
		// dircount counts entry3-sized directory information: fileid,
		// name and cookie.
		dsize := uint32(8 + 4 + len(name) + pad(len(name)) + 8)
		if plus {
			if info != nil {
				s.postOp(&e, &node{id: id, path: p, info: info})
			} else {
				e.boolean(false)
			}
			e.boolean(true) // post_op_fh3
			e.opaque(encodeFH(id))
		}
		// +8: the final "no more entries" and eof words.
		fits := uint64(len(w.b)-start)+uint64(len(e.b))+8 <= uint64(maxcount)
		if fits && plus && dircount > 0 && emitted > 0 && dirBytes+dsize > dircount {
			fits = false
		}
		if !fits {
			break
		}
		w.b = append(w.b, e.b...)
		dirBytes += dsize
		emitted++
	}
	if emitted == 0 && idx < total {
		w.b = w.b[:start]
		return fail(nfsErrTooSmall)
	}
	w.boolean(false)
	w.boolean(idx >= total)
	return true
}

func (s *Server) fsstat(ctx context.Context, _ *call, r *xdrReader, w *xdrWriter) bool {
	n, st, ok := s.resolveFH(r)
	if !ok {
		return false
	}
	if st != nfsOK {
		w.u32(st)
		s.postOp(w, nil)
		return true
	}
	v := FSStat{
		TotalBytes: 1 << 40, FreeBytes: 1 << 39, AvailBytes: 1 << 39,
		TotalFiles: 1 << 24, FreeFiles: 1 << 23, AvailFiles: 1 << 23,
	}
	if s.stat != nil {
		v = s.stat(ctx)
	}
	w.u32(nfsOK)
	s.postOp(w, &n)
	w.u64(v.TotalBytes)
	w.u64(v.FreeBytes)
	w.u64(v.AvailBytes)
	w.u64(v.TotalFiles)
	w.u64(v.FreeFiles)
	w.u64(v.AvailFiles)
	w.u32(0) // invarsec
	return true
}

func (s *Server) fsinfo(_ context.Context, _ *call, r *xdrReader, w *xdrWriter) bool {
	n, st, ok := s.resolveFH(r)
	if !ok {
		return false
	}
	if st != nfsOK {
		w.u32(st)
		s.postOp(w, nil)
		return true
	}
	w.u32(nfsOK)
	s.postOp(w, &n)
	w.u32(rtmax)  // rtmax
	w.u32(rtmax)  // rtpref
	w.u32(rtmult) // rtmult
	w.u32(rtmax)  // wtmax
	w.u32(rtmax)  // wtpref
	w.u32(rtmult) // wtmult
	w.u32(dtpref)
	w.u64(math.MaxInt64) // maxfilesize
	w.u32(1)             // time_delta.seconds
	w.u32(0)             // time_delta.nseconds
	w.u32(fsfLink | fsfSymlink | fsfHomo | fsfSetTime)
	return true
}

func (s *Server) pathconf(_ context.Context, _ *call, r *xdrReader, w *xdrWriter) bool {
	n, st, ok := s.resolveFH(r)
	if !ok {
		return false
	}
	if st != nfsOK {
		w.u32(st)
		s.postOp(w, nil)
		return true
	}
	w.u32(nfsOK)
	s.postOp(w, &n)
	w.u32(32767)     // linkmax
	w.u32(nameMax)   // name_max
	w.boolean(true)  // no_trunc
	w.boolean(true)  // chown_restricted
	w.boolean(false) // case_insensitive
	w.boolean(true)  // case_preserving
	return true
}

// readOnly answers every mutating procedure with NFS3ERR_ROFS and the
// failure body RFC 1813 gives it. Each of their arguments starts with a
// file handle; its attributes go in the post-op slot when it resolves.
func (s *Server) readOnly(_ context.Context, c *call, r *xdrReader, w *xdrWriter) bool {
	var np *node
	if fh := r.opaque(nfsFHMax); r.err == nil {
		if n, st := s.resolve(fh); st == nfsOK {
			np = &n
		}
	}
	w.u32(nfsErrROFS)
	switch c.proc {
	case procRename: // fromdir_wcc, todir_wcc
		s.wcc(w, np)
		s.wcc(w, nil)
	case procLink: // file_attributes, linkdir_wcc
		s.postOp(w, np)
		s.wcc(w, nil)
	default: // SETATTR, WRITE, CREATE, MKDIR, SYMLINK, MKNOD, REMOVE, RMDIR, COMMIT
		s.wcc(w, np)
	}
	return true
}
