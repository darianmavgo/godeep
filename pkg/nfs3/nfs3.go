// Package nfs3 is a read-only NFSv3 server (RFC 1813) for any io/fs.FS.
//
// One TCP port carries every ONC-RPC v2 program the macOS client needs
// (RFC 5531, record marking §11): NFS v3 (100003), MOUNT v3 (100005) and a
// minimal portmapper v2 (100000) that points back at the same port. So
//
//	mount_nfs -o rdonly,nolocks,vers=3,tcp,port=P,mountport=P 127.0.0.1:/ /mnt
//
// mounts the file system with no rpcbind, no kernel extension and no FUSE.
//
// File handles are 8 bytes: a big-endian uint64 from a path <-> ID table
// that lives as long as the Server (the root "." is 1). Every mutating
// procedure answers NFS3ERR_ROFS with the wcc_data RFC 1813 requires.
//
// Symbolic links are visible when the file system implements fs.ReadLinkFS
// (or just Lstat / ReadLink methods); otherwise links look like their
// targets and READLINK answers NFS3ERR_NOTSUPP.
package nfs3

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path"
	"strings"
	"sync"
)

// Owner is the uid/gid reported for every file.
type Owner struct {
	UID, GID uint32
}

// FSStat is what FSSTAT reports.
type FSStat struct {
	TotalBytes, FreeBytes, AvailBytes uint64
	TotalFiles, FreeFiles, AvailFiles uint64
}

// Options configure a Server. The zero value is usable.
type Options struct {
	// ExportPath is the path clients mount and EXPORT lists. Default "/".
	// MNT also accepts a directory below it ("/export/sub").
	ExportPath string
	// Owner is reported as every file's uid/gid. Default: this process's
	// uid/gid, or 0 where the platform has none.
	Owner *Owner
	// FSID is reported in every fattr3. Default 0x676f64656570 ("godeep").
	FSID uint64
	// Stat supplies FSSTAT numbers. Default: fixed non-zero values, so
	// Finder shows a valid volume.
	Stat func(ctx context.Context) FSStat
	// Logger receives debug and error logs. Default: discarded.
	Logger *slog.Logger
	// Go starts a goroutine. godeep programs pass p.Go so connection
	// goroutines are accounted to their Proc. Default: a go statement.
	Go func(fn func())
}

// Server serves one fs.FS. It is safe to call Serve more than once,
// concurrently, on different listeners; they share the handle table.
type Server struct {
	fsys   fs.FS
	export string
	uid    uint32
	gid    uint32
	fsid   uint64
	stat   func(ctx context.Context) FSStat
	log    *slog.Logger
	spawn  func(fn func())
	h      *handles
	dirs   dirCache
}

const defaultFSID = 0x676f64656570

// NewServer returns a Server for fsys.
func NewServer(fsys fs.FS, opts Options) *Server {
	s := &Server{
		fsys:  fsys,
		fsid:  opts.FSID,
		stat:  opts.Stat,
		log:   opts.Logger,
		spawn: opts.Go,
		h:     newHandles(),
	}
	s.export = path.Clean("/" + opts.ExportPath)
	if s.fsid == 0 {
		s.fsid = defaultFSID
	}
	if opts.Owner != nil {
		s.uid, s.gid = opts.Owner.UID, opts.Owner.GID
	} else {
		if u := os.Getuid(); u > 0 {
			s.uid = uint32(u)
		}
		if g := os.Getgid(); g > 0 {
			s.gid = uint32(g)
		}
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	if s.spawn == nil {
		s.spawn = func(fn func()) { go fn() }
	}
	return s
}

// Limits.
const (
	// maxMessage caps one reassembled RPC record. The largest legal call
	// (a WRITE we refuse anyway) is far smaller.
	maxMessage = 4 << 20
	// maxInflight caps concurrent calls per connection (macOS pipelines).
	maxInflight = 16
)

// Serve accepts connections on ln until ctx is cancelled or Accept fails.
// On return the listener and every connection it accepted are closed and
// every goroutine it started has exited. It returns ctx.Err() after a
// cancel, else the Accept error.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	if err := ctx.Err(); err != nil {
		ln.Close()
		return err
	}
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		conns  = map[net.Conn]struct{}{}
		closed bool
		stop   = make(chan struct{})
	)
	wg.Add(1)
	s.spawn(func() {
		defer wg.Done()
		select {
		case <-ctx.Done():
		case <-stop:
		}
		ln.Close()
		mu.Lock()
		closed = true
		for c := range conns {
			closeConn(c)
		}
		mu.Unlock()
	})

	var err error
	for {
		c, aerr := ln.Accept()
		if aerr != nil {
			if ctx.Err() != nil {
				err = ctx.Err()
				break
			}
			var ne net.Error
			if errors.As(aerr, &ne) && ne.Timeout() {
				continue
			}
			err = aerr
			break
		}
		mu.Lock()
		if closed {
			mu.Unlock()
			c.Close()
			continue
		}
		conns[c] = struct{}{}
		mu.Unlock()
		wg.Add(1)
		s.spawn(func() {
			defer wg.Done()
			s.serveConn(ctx, c)
			mu.Lock()
			delete(conns, c)
			mu.Unlock()
			closeConn(c)
		})
	}
	close(stop)
	wg.Wait()
	return err
}

// closeConn shuts the write side first, so the client gets a FIN (EOF
// after the last reply) even when unread calls make Close send a RST,
// which macOS may drop under its RST rate limit.
func closeConn(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		cw.CloseWrite()
	}
	c.Close()
}

// serveConn reads record-marked calls and answers them, up to maxInflight
// at a time. Replies may go out in any order; the client matches XIDs.
func (s *Server) serveConn(ctx context.Context, c net.Conn) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg  sync.WaitGroup
		wmu sync.Mutex
		sem = make(chan struct{}, maxInflight)
	)
	defer wg.Wait()
	local := c.LocalAddr()
	br := bufio.NewReaderSize(c, 64<<10)
	for {
		msg, err := readRecord(br, maxMessage)
		if err != nil {
			if !errors.Is(err, io.EOF) && ctx.Err() == nil {
				s.log.Debug("nfs3: connection closed", "remote", c.RemoteAddr(), "err", err)
			}
			return
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			return
		}
		wg.Add(1)
		s.spawn(func() {
			defer wg.Done()
			defer func() { <-sem }()
			reply := s.handle(ctx, msg, local)
			if reply == nil {
				return
			}
			wmu.Lock()
			_, err := c.Write(reply)
			wmu.Unlock()
			if err != nil {
				cancel()
				closeConn(c)
			}
		})
	}
}

// readRecord reassembles one RPC record from its fragments (RFC 5531 §11):
// each fragment starts with a 4-byte header whose bit 31 marks the last
// fragment and whose low 31 bits are the fragment length.
func readRecord(r io.Reader, max int) ([]byte, error) {
	var msg []byte
	var hdr [4]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			if len(msg) > 0 && errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		h := binary.BigEndian.Uint32(hdr[:])
		last := h&0x80000000 != 0
		n := int(h & 0x7fffffff)
		if n > max-len(msg) {
			return nil, fmt.Errorf("nfs3: rpc record over %d bytes", max)
		}
		start := len(msg)
		msg = append(msg, make([]byte, n)...)
		if _, err := io.ReadFull(r, msg[start:]); err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		if last {
			return msg, nil
		}
	}
}

// ONC RPC v2 constants (RFC 5531).
const (
	rpcCall  = 0
	rpcReply = 1

	msgAccepted = 0
	msgDenied   = 1

	acceptSuccess      = 0
	acceptProgUnavail  = 1
	acceptProgMismatch = 2
	acceptProcUnavail  = 3
	acceptGarbageArgs  = 4
	acceptSystemErr    = 5

	rejectRPCMismatch = 0
	rejectAuthError   = 1

	authBadCred = 1

	authNone = 0
	authSys  = 1

	progPortmap = 100000
	progNFS     = 100003
	progMount   = 100005

	maxAuthBody = 400
)

// call is a decoded RPC call header plus its arguments.
type call struct {
	prog, vers, proc uint32
	local            net.Addr
}

// handler decodes args from r and writes the procedure's result to w. It
// returns false if the arguments could not be decoded (GARBAGE_ARGS).
type handler func(ctx context.Context, c *call, r *xdrReader, w *xdrWriter) bool

// handle answers one RPC record. It returns the record-marked reply, or nil
// when nothing should be sent (not a call, or the connection is closing).
func (s *Server) handle(ctx context.Context, msg []byte, local net.Addr) (reply []byte) {
	if ctx.Err() != nil {
		return nil
	}
	r := &xdrReader{b: msg}
	xid := r.u32()
	if r.u32() != rpcCall || r.err != nil {
		return nil
	}
	w := &xdrWriter{b: make([]byte, 4, 512)} // 4: record mark, filled in below
	w.u32(xid)
	w.u32(rpcReply)
	finish := func() []byte {
		binary.BigEndian.PutUint32(w.b[:4], 0x80000000|uint32(len(w.b)-4))
		return w.b
	}
	accepted := func(stat uint32) {
		w.u32(msgAccepted)
		w.u32(authNone) // verifier: AUTH_NONE, empty
		w.u32(0)
		w.u32(stat)
	}

	rpcvers := r.u32()
	c := &call{prog: r.u32(), vers: r.u32(), proc: r.u32(), local: local}
	credFlavor := r.u32()
	credBody := r.opaque(maxAuthBody)
	r.u32() // verifier flavor
	r.opaque(maxAuthBody)
	if r.err != nil {
		accepted(acceptGarbageArgs)
		return finish()
	}
	if rpcvers != 2 {
		w.u32(msgDenied)
		w.u32(rejectRPCMismatch)
		w.u32(2)
		w.u32(2)
		return finish()
	}
	if !validCred(credFlavor, credBody) {
		w.u32(msgDenied)
		w.u32(rejectAuthError)
		w.u32(authBadCred)
		return finish()
	}

	var h handler
	var low, high uint32
	switch c.prog {
	case progNFS:
		low, high = 3, 3
		if c.vers == 3 {
			h = s.nfsProc(c.proc)
		}
	case progMount:
		low, high = 3, 3
		if c.vers == 3 {
			h = s.mountProc(c.proc)
		}
	case progPortmap:
		low, high = 2, 2
		if c.vers == 2 {
			h = s.portmapProc(c.proc)
		}
	default:
		accepted(acceptProgUnavail)
		return finish()
	}
	if c.vers < low || c.vers > high {
		accepted(acceptProgMismatch)
		w.u32(low)
		w.u32(high)
		return finish()
	}
	if h == nil {
		s.log.Debug("nfs3: proc unavail", "prog", c.prog, "vers", c.vers, "proc", c.proc)
		accepted(acceptProcUnavail)
		return finish()
	}
	s.log.Debug("nfs3: call", "prog", c.prog, "vers", c.vers, "proc", c.proc)

	accepted(acceptSuccess)
	statAt := len(w.b) - 4
	defer func() {
		if p := recover(); p != nil {
			s.log.Error("nfs3: panic in procedure", "prog", c.prog, "proc", c.proc, "panic", p)
			w.b = w.b[:statAt+4]
			binary.BigEndian.PutUint32(w.b[statAt:], acceptSystemErr)
			reply = finish()
		}
	}()
	if !h(ctx, c, r, w) {
		w.b = w.b[:statAt+4]
		binary.BigEndian.PutUint32(w.b[statAt:], acceptGarbageArgs)
	}
	if ctx.Err() != nil {
		return nil
	}
	return finish()
}

// validCred accepts AUTH_NONE and well-formed AUTH_SYS credentials. The
// server never uses the uid in them: every caller gets the same read-only
// view.
func validCred(flavor uint32, body []byte) bool {
	switch flavor {
	case authNone:
		return true
	case authSys:
		r := &xdrReader{b: body}
		r.u32()       // stamp
		r.opaque(255) // machinename
		r.u32()       // uid
		r.u32()       // gid
		n := r.u32()  // gids
		if n > 16 {
			return false
		}
		for i := uint32(0); i < n; i++ {
			r.u32()
		}
		return r.err == nil
	}
	return false
}

// portmap v2 (RFC 1833 §3): just enough that a client which asks where
// NFS or MOUNT live is told "this port".
const (
	pmapNull    = 0
	pmapGetport = 3
	pmapDump    = 4
	ipprotoTCP  = 6
)

func (s *Server) portmapProc(proc uint32) handler {
	switch proc {
	case pmapNull:
		return func(context.Context, *call, *xdrReader, *xdrWriter) bool { return true }
	case pmapGetport:
		return func(_ context.Context, c *call, r *xdrReader, w *xdrWriter) bool {
			prog, vers, prot := r.u32(), r.u32(), r.u32()
			r.u32() // port, ignored
			if r.err != nil {
				return false
			}
			var port uint32
			if prot == ipprotoTCP && (prog == progPortmap && vers == 2 || (prog == progNFS || prog == progMount) && vers == 3) {
				port = localPort(c.local)
			}
			w.u32(port)
			return true
		}
	case pmapDump:
		return func(_ context.Context, c *call, _ *xdrReader, w *xdrWriter) bool {
			port := localPort(c.local)
			for _, m := range [][2]uint32{{progPortmap, 2}, {progMount, 3}, {progNFS, 3}} {
				w.boolean(true)
				w.u32(m[0])
				w.u32(m[1])
				w.u32(ipprotoTCP)
				w.u32(port)
			}
			w.boolean(false)
			return true
		}
	}
	return nil
}

func localPort(a net.Addr) uint32 {
	if t, ok := a.(*net.TCPAddr); ok {
		return uint32(t.Port)
	}
	return 0
}

// MOUNT v3 (RFC 1813 appendix I).
const (
	mountNull    = 0
	mountMnt     = 1
	mountDump    = 2
	mountUmnt    = 3
	mountUmntall = 4
	mountExport  = 5

	mnt3OK     = 0
	mnt3NoEnt  = 2
	mnt3IO     = 5
	mnt3Acces  = 13
	mnt3NotDir = 20
	mnt3Inval  = 22

	mntPathLen = 1024
)

func (s *Server) mountProc(proc uint32) handler {
	switch proc {
	case mountNull, mountUmntall:
		return func(context.Context, *call, *xdrReader, *xdrWriter) bool { return true }
	case mountUmnt:
		return func(_ context.Context, _ *call, r *xdrReader, _ *xdrWriter) bool {
			r.str(mntPathLen)
			return r.err == nil
		}
	case mountDump:
		// We keep no mount list: an empty mountlist.
		return func(_ context.Context, _ *call, _ *xdrReader, w *xdrWriter) bool {
			w.boolean(false)
			return true
		}
	case mountExport:
		// One export, no groups (= every host).
		return func(_ context.Context, _ *call, _ *xdrReader, w *xdrWriter) bool {
			w.boolean(true)
			w.str(s.export)
			w.boolean(false)
			w.boolean(false)
			return true
		}
	case mountMnt:
		return s.mountMnt
	}
	return nil
}

func (s *Server) mountMnt(_ context.Context, _ *call, r *xdrReader, w *xdrWriter) bool {
	dp := r.str(mntPathLen)
	if r.err != nil {
		return false
	}
	p, ok := s.exportRel(dp)
	if !ok {
		w.u32(mnt3NoEnt)
		return true
	}
	info, err := s.lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		w.u32(mnt3NoEnt)
		return true
	case errors.Is(err, fs.ErrPermission):
		w.u32(mnt3Acces)
		return true
	case errors.Is(err, fs.ErrInvalid):
		w.u32(mnt3Inval)
		return true
	case err != nil:
		w.u32(mnt3IO)
		return true
	case !info.IsDir():
		w.u32(mnt3NotDir)
		return true
	}
	w.u32(mnt3OK)
	w.opaque(encodeFH(s.h.id(p)))
	// AUTH_SYS first: it is what Linux nfsd advertises and what the macOS
	// client picks by default; AUTH_NONE is accepted too.
	w.u32(2)
	w.u32(authSys)
	w.u32(authNone)
	return true
}

// exportRel maps a MOUNT dirpath to a clean fs path: the export itself is
// ".", a directory below it is its relative path.
func (s *Server) exportRel(dp string) (string, bool) {
	dp = path.Clean("/" + dp)
	var rel string
	switch {
	case s.export == "/":
		rel = strings.TrimPrefix(dp, "/")
	case dp == s.export:
		rel = ""
	case strings.HasPrefix(dp, s.export+"/"):
		rel = dp[len(s.export)+1:]
	default:
		return "", false
	}
	if rel == "" {
		return ".", true
	}
	if !fs.ValidPath(rel) {
		return "", false
	}
	return rel, true
}
