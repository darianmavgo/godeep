//go:build !aix && !plan9 && !wasip1

package sh

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/storage/filesystem"

	"github.com/go-git/go-billy/v5"

	"godeep/kernel/vfs"
)

// vfsBilly is a godeep volume (kernel/vfs: ram:, GODEEPDATA:, host:, a
// FAT/ext4/sqlfs partition, a 9P share) as the billy.Filesystem go-git
// stores repositories and worktrees on. Paths are slash paths under root,
// an io/fs path in the volume ("." for its top).
//
// Files opened for writing are buffered in memory and written back with
// the volume's WriteFile on Close (or Unlock): vfs.Writable has whole-file
// and offset writes but no open handles.
type vfsBilly struct {
	vol   vfs.Volume
	root  string
	locks *vfsLockTable
}

// vfsLockTable is billy's file Lock, per path, and the files open for
// writing, shared by a filesystem and its chroots.
type vfsLockTable struct {
	mu      sync.Mutex
	locks   map[string]*sync.Mutex
	writers map[string]*vfsRWFile
	// exec is the files git has as executable. Volumes can't be told
	// (vfs.Writable has no modes, FAT has nowhere to put one), and without
	// this every such file would show as changed, and lose its mode in the
	// next commit.
	exec map[string]bool
}

func (t *vfsLockTable) setExec(full string, on bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if on {
		if t.exec == nil {
			t.exec = map[string]bool{}
		}
		t.exec[full] = true
	} else {
		delete(t.exec, full)
	}
}

// info is fi with the mode git knows.
func (t *vfsLockTable) info(full string, fi os.FileInfo) os.FileInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.exec[full] && fi.Mode().IsRegular() {
		return execInfo{fi}
	}
	return fi
}

type execInfo struct{ os.FileInfo }

func (i execInfo) Mode() os.FileMode { return i.FileInfo.Mode() | 0o111 }

// writer is the file open for writing at full, or nil.
func (t *vfsLockTable) writer(full string) *vfsRWFile {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.writers[full]
}

func (t *vfsLockTable) setWriter(full string, f *vfsRWFile) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.writers == nil {
		t.writers = map[string]*vfsRWFile{}
	}
	t.writers[full] = f
}

func (t *vfsLockTable) dropWriter(full string, f *vfsRWFile) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.writers[full] == f {
		delete(t.writers, full)
	}
}

func (t *vfsLockTable) get(key string) *sync.Mutex {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.locks == nil {
		t.locks = map[string]*sync.Mutex{}
	}
	m := t.locks[key]
	if m == nil {
		m = &sync.Mutex{}
		t.locks[key] = m
	}
	return m
}

func newVFSBilly(vol vfs.Volume, root string) *vfsBilly {
	return &vfsBilly{vol: vol, root: vfs.Clean(strings.ReplaceAll(root, "\\", "/")), locks: &vfsLockTable{}}
}

func (b *vfsBilly) writable() (vfs.Writable, bool) {
	if !vfs.IsWritable(b.vol) {
		return nil, false
	}
	return b.vol.(vfs.Writable), true
}

func (b *vfsBilly) Capabilities() billy.Capability {
	if _, ok := b.writable(); !ok {
		return billy.ReadCapability | billy.SeekCapability | billy.LockCapability
	}
	return billy.AllCapabilities
}

func (b *vfsBilly) Join(elem ...string) string {
	for i := range elem {
		elem[i] = strings.ReplaceAll(elem[i], "\\", "/")
	}
	return path.Join(elem...)
}

// resolve turns a name relative to this filesystem into the volume's
// io/fs path, refusing names that climb out of root.
func (b *vfsBilly) resolve(name string) (string, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	name = strings.TrimLeft(name, "/")
	rel := path.Clean("/" + name)[1:] // "" for the root; ".." cannot escape "/"
	if c := path.Clean(name); c == ".." || strings.HasPrefix(c, "../") {
		return "", billy.ErrCrossedBoundary
	}
	switch {
	case rel == "":
		return b.root, nil
	case b.root == ".":
		return rel, nil
	}
	return b.root + "/" + rel, nil
}

func (b *vfsBilly) Stat(name string) (os.FileInfo, error) {
	full, err := b.resolve(name)
	if err != nil {
		return nil, err
	}
	fi, err := fs.Stat(b.vol, full)
	if err != nil {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: notExist(err)}
	}
	return b.locks.info(full, fi), nil
}

// notExist keeps fs.ErrNotExist visible to os.IsNotExist, which go-git
// uses (it doesn't unwrap; errors.Is does).
func notExist(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fs.ErrNotExist
	}
	return err
}

func (b *vfsBilly) Lstat(name string) (os.FileInfo, error) { return b.Stat(name) }

func (b *vfsBilly) ReadDir(name string) ([]os.FileInfo, error) {
	full, err := b.resolve(name)
	if err != nil {
		return nil, err
	}
	ents, err := fs.ReadDir(b.vol, full)
	if err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: notExist(err)}
	}
	out := make([]os.FileInfo, 0, len(ents))
	for _, e := range ents {
		fi, err := e.Info()
		if err != nil {
			return nil, err
		}
		out = append(out, b.locks.info(path.Join(full, e.Name()), fi))
	}
	return out, nil
}

func (b *vfsBilly) MkdirAll(name string, _ os.FileMode) error {
	w, ok := b.writable()
	if !ok {
		return billy.ErrReadOnly
	}
	full, err := b.resolve(name)
	if err != nil {
		return err
	}
	return vfsMkdirAll(b.vol, w, full)
}

// vfsMkdirAll makes dir (an io/fs path) and its parents in a writable volume.
func vfsMkdirAll(vol vfs.Volume, w vfs.Writable, dir string) error {
	if dir == "." || dir == "" {
		return nil
	}
	cur := ""
	for _, part := range strings.Split(dir, "/") {
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		fi, err := fs.Stat(vol, cur)
		if err == nil {
			if !fi.IsDir() {
				return &fs.PathError{Op: "mkdir", Path: cur, Err: errors.New("not a directory")}
			}
			continue
		}
		if err := w.Mkdir(cur); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}

func (b *vfsBilly) Remove(name string) error {
	w, ok := b.writable()
	if !ok {
		return billy.ErrReadOnly
	}
	full, err := b.resolve(name)
	if err != nil {
		return err
	}
	if err := w.Remove(full); err != nil {
		return &fs.PathError{Op: "remove", Path: name, Err: notExist(err)}
	}
	return nil
}

func (b *vfsBilly) Rename(from, to string) error {
	w, ok := b.writable()
	if !ok {
		return billy.ErrReadOnly
	}
	f, err := b.resolve(from)
	if err != nil {
		return err
	}
	t, err := b.resolve(to)
	if err != nil {
		return err
	}
	if err := vfsMkdirAll(b.vol, w, path.Dir(t)); err != nil {
		return err
	}
	err = w.Rename(f, t)
	if err == nil {
		return nil
	}
	// Some filesystems (FAT) refuse to rename onto an existing file; billy
	// promises os.Rename's replace.
	if fi, serr := fs.Stat(b.vol, t); serr == nil && !fi.IsDir() {
		if rerr := w.Remove(t); rerr == nil {
			return w.Rename(f, t)
		}
	}
	return err
}

func (b *vfsBilly) TempFile(dir, prefix string) (billy.File, error) {
	if _, ok := b.writable(); !ok {
		return nil, billy.ErrReadOnly
	}
	if dir == "" {
		dir = "tmp"
	}
	if err := b.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	for range 10 {
		var r [8]byte
		if _, err := rand.Read(r[:]); err != nil {
			return nil, err
		}
		f, err := b.OpenFile(b.Join(dir, prefix+hex.EncodeToString(r[:])), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return f, err
	}
	return nil, errors.New("tempfile: no free name")
}

func (b *vfsBilly) Chroot(sub string) (billy.Filesystem, error) {
	full, err := b.resolve(sub)
	if err != nil {
		return nil, err
	}
	return &vfsBilly{vol: b.vol, root: full, locks: b.locks}, nil
}

func (b *vfsBilly) Root() string {
	if b.root == "." {
		return "/"
	}
	return "/" + b.root
}

func (b *vfsBilly) Symlink(_, _ string) error         { return billy.ErrNotSupported }
func (b *vfsBilly) Readlink(_ string) (string, error) { return "", billy.ErrNotSupported }

func (b *vfsBilly) Create(name string) (billy.File, error) {
	return b.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}

func (b *vfsBilly) Open(name string) (billy.File, error) {
	return b.OpenFile(name, os.O_RDONLY, 0)
}

func (b *vfsBilly) OpenFile(name string, flag int, perm os.FileMode) (billy.File, error) {
	full, err := b.resolve(name)
	if err != nil {
		return nil, err
	}
	name = strings.ReplaceAll(name, "\\", "/")
	if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) == 0 {
		// A file still open for writing is read from its writer's buffer:
		// go-git indexes a pack through a second handle while it is still
		// writing it, and the volume has nothing until the writer closes.
		if wf := b.locks.writer(full); wf != nil {
			v := &vfsLiveView{f: wf}
			return &vfsROFile{name: name, f: v, ra: v, sk: v, rd: v, lock: b.locks.get(full)}, nil
		}
		f, err := b.vol.Open(full)
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: name, Err: notExist(err)}
		}
		ra, okA := f.(io.ReaderAt)
		sk, okS := f.(io.Seeker)
		if okA && okS {
			return &vfsROFile{name: name, f: f, ra: ra, sk: sk, lock: b.locks.get(full)}, nil
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			return nil, err
		}
		r := bytes.NewReader(data)
		return &vfsROFile{name: name, f: io.NopCloser(r), ra: r, sk: r, rd: r, lock: b.locks.get(full)}, nil
	}
	w, ok := b.writable()
	if !ok {
		return nil, billy.ErrReadOnly
	}
	st, serr := fs.Stat(b.vol, full)
	exists := serr == nil
	if !exists && flag&os.O_CREATE != 0 {
		b.locks.setExec(full, perm&0o111 != 0)
	}
	switch {
	case exists && flag&os.O_CREATE != 0 && flag&os.O_EXCL != 0:
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrExist}
	case !exists && flag&os.O_CREATE == 0:
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	case exists && st.IsDir():
		return nil, &fs.PathError{Op: "open", Path: name, Err: errors.New("is a directory")}
	}
	var buf []byte
	if exists && flag&os.O_TRUNC == 0 {
		if buf, err = fs.ReadFile(b.vol, full); err != nil {
			return nil, err
		}
	} else {
		if err := vfsMkdirAll(b.vol, w, path.Dir(full)); err != nil {
			return nil, err
		}
		if err := w.WriteFile(full, nil); err != nil {
			return nil, err
		}
	}
	f := &vfsRWFile{name: name, full: full, w: w, buf: buf, appendMode: flag&os.O_APPEND != 0,
		readable: flag&(os.O_WRONLY) == 0, lock: b.locks.get(full), tab: b.locks}
	if f.appendMode {
		f.off = int64(len(buf))
	}
	b.locks.setWriter(full, f)
	return f, nil
}

// vfsROFile is a file open for reading.
type vfsROFile struct {
	name   string
	f      io.Closer
	ra     io.ReaderAt
	sk     io.Seeker
	rd     io.Reader // nil: f is the reader
	lock   *sync.Mutex
	locked bool
}

func (f *vfsROFile) Name() string { return f.name }
func (f *vfsROFile) Read(p []byte) (int, error) {
	if f.rd != nil {
		return f.rd.Read(p)
	}
	return f.f.(io.Reader).Read(p)
}
func (f *vfsROFile) ReadAt(p []byte, off int64) (int, error)   { return f.ra.ReadAt(p, off) }
func (f *vfsROFile) Seek(off int64, whence int) (int64, error) { return f.sk.Seek(off, whence) }
func (f *vfsROFile) Write([]byte) (int, error)                 { return 0, fmt.Errorf("%s: not open for writing", f.name) }
func (f *vfsROFile) Truncate(int64) error                      { return fmt.Errorf("%s: not open for writing", f.name) }
func (f *vfsROFile) Close() error {
	if f.locked {
		f.locked = false
		f.lock.Unlock()
	}
	return f.f.Close()
}
func (f *vfsROFile) Lock() error   { f.lock.Lock(); f.locked = true; return nil }
func (f *vfsROFile) Unlock() error { f.locked = false; f.lock.Unlock(); return nil }

// vfsRWFile is a file open for writing: its contents in memory, written
// to the volume when it's closed (and when it's unlocked).
type vfsRWFile struct {
	mu         sync.Mutex
	name, full string
	w          vfs.Writable
	buf        []byte
	off        int64
	appendMode bool
	readable   bool
	dirty      bool
	closed     bool
	lock       *sync.Mutex
	locked     bool
	tab        *vfsLockTable
}

// vfsLiveView reads a vfsRWFile's buffer as it grows, with its own offset.
type vfsLiveView struct {
	f   *vfsRWFile
	mu  sync.Mutex
	off int64
}

func (v *vfsLiveView) ReadAt(p []byte, off int64) (int, error) {
	v.f.mu.Lock()
	defer v.f.mu.Unlock()
	if off < 0 {
		return 0, fs.ErrInvalid
	}
	if off >= int64(len(v.f.buf)) {
		return 0, io.EOF
	}
	n := copy(p, v.f.buf[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (v *vfsLiveView) Read(p []byte) (int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	n, err := v.ReadAt(p, v.off)
	v.off += int64(n)
	if err == io.EOF && n > 0 {
		err = nil
	}
	return n, err
}

func (v *vfsLiveView) Seek(off int64, whence int) (int64, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	n := off
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		n += v.off
	case io.SeekEnd:
		v.f.mu.Lock()
		n += int64(len(v.f.buf))
		v.f.mu.Unlock()
	default:
		return 0, fs.ErrInvalid
	}
	if n < 0 {
		return 0, fs.ErrInvalid
	}
	v.off = n
	return n, nil
}

func (v *vfsLiveView) Close() error { return nil }

func (f *vfsRWFile) Name() string { return f.name }

func (f *vfsRWFile) Read(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return 0, fs.ErrClosed
	}
	if f.off >= int64(len(f.buf)) {
		return 0, io.EOF
	}
	n := copy(p, f.buf[f.off:])
	f.off += int64(n)
	return n, nil
}

func (f *vfsRWFile) ReadAt(p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return 0, fs.ErrClosed
	}
	if off < 0 {
		return 0, fs.ErrInvalid
	}
	if off >= int64(len(f.buf)) {
		return 0, io.EOF
	}
	n := copy(p, f.buf[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (f *vfsRWFile) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return 0, fs.ErrClosed
	}
	if f.appendMode {
		f.off = int64(len(f.buf))
	}
	end := f.off + int64(len(p))
	if end > int64(len(f.buf)) {
		if end <= int64(cap(f.buf)) {
			f.buf = f.buf[:end]
		} else {
			nb := make([]byte, end, max(end, 2*int64(cap(f.buf))))
			copy(nb, f.buf)
			f.buf = nb
		}
	}
	copy(f.buf[f.off:], p)
	f.off = end
	f.dirty = true
	return len(p), nil
}

func (f *vfsRWFile) Seek(off int64, whence int) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	switch whence {
	case io.SeekStart:
		n = off
	case io.SeekCurrent:
		n = f.off + off
	case io.SeekEnd:
		n = int64(len(f.buf)) + off
	default:
		return 0, fs.ErrInvalid
	}
	if n < 0 {
		return 0, fs.ErrInvalid
	}
	f.off = n
	return n, nil
}

func (f *vfsRWFile) Truncate(size int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if size < 0 {
		return fs.ErrInvalid
	}
	if size <= int64(len(f.buf)) {
		f.buf = f.buf[:size]
	} else {
		f.buf = append(f.buf, make([]byte, size-int64(len(f.buf)))...)
	}
	f.dirty = true
	return nil
}

func (f *vfsRWFile) flushLocked() error {
	if !f.dirty {
		return nil
	}
	if err := f.w.WriteFile(f.full, f.buf); err != nil {
		return err
	}
	f.dirty = false
	return nil
}

func (f *vfsRWFile) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return fs.ErrClosed
	}
	err := f.flushLocked()
	f.closed = true
	if f.tab != nil {
		f.tab.dropWriter(f.full, f)
	}
	if f.locked {
		f.locked = false
		f.lock.Unlock()
	}
	return err
}

func (f *vfsRWFile) Lock() error {
	f.lock.Lock()
	f.mu.Lock()
	f.locked = true
	f.mu.Unlock()
	return nil
}

func (f *vfsRWFile) Unlock() error {
	f.mu.Lock()
	err := f.flushLocked()
	wasLocked := f.locked
	f.locked = false
	f.mu.Unlock()
	if wasLocked {
		f.lock.Unlock()
	}
	return err
}

// vfsRepo is a repository found on a godeep volume.
type vfsRepo struct {
	r      *git.Repository
	wt     billy.Filesystem // nil: bare
	root   string           // the worktree's (or bare repo's) io/fs path in vol
	vol    string           // volume name
	prefix string           // the shell's directory below root ("" at root)
}

// openVFSGitRepo finds the repository holding the shell's current
// directory (env.Cwd) in godeep's namespace, as git does: the nearest
// directory upwards with a .git directory, or a bare repository.
func openVFSGitRepo(ctx context.Context, env Env, dir string) (*vfsRepo, error) {
	if dir == "" {
		dir = "."
	}
	volName, rel, isRoot, err := resolveShellPath(env, dir)
	if err != nil {
		return nil, err
	}
	if isRoot {
		return nil, errors.New("git: not a git repository (the root lists volumes)")
	}
	vol, err := env.FS.Open(ctx, volName)
	if err != nil {
		return nil, err
	}
	cur := rel
	for {
		join := func(n string) string {
			if cur == "." {
				return n
			}
			return cur + "/" + n
		}
		if fi, err := fs.Stat(vol, join(".git")); err == nil && fi.IsDir() {
			wt := newVFSBilly(vol, cur)
			dot, _ := wt.Chroot(".git")
			r, err := git.Open(filesystem.NewStorage(dot, cache.NewObjectLRUDefault()), wt)
			if err != nil {
				return nil, err
			}
			idx, err := r.Storer.Index()
			if err != nil {
				return nil, err
			}
			for _, e := range idx.Entries {
				if e.Mode == filemode.Executable {
					wt.locks.setExec(join(e.Name), true)
				}
			}
			return &vfsRepo{r: r, wt: wt, root: cur, vol: volName, prefix: relBelow(cur, rel)}, nil
		}
		_, herr := fs.Stat(vol, join("HEAD"))
		ci, cerr := fs.Stat(vol, join("config"))
		_, oerr := fs.Stat(vol, join("objects"))
		if herr == nil && cerr == nil && oerr == nil && !ci.IsDir() {
			r, err := git.Open(filesystem.NewStorage(newVFSBilly(vol, cur), cache.NewObjectLRUDefault()), nil)
			if err != nil {
				return nil, err
			}
			return &vfsRepo{r: r, root: cur, vol: volName, prefix: relBelow(cur, rel)}, nil
		}
		if cur == "." {
			return nil, fmt.Errorf("git: not a git repository (or any parent up to %s:)", volName)
		}
		cur = path.Dir(cur)
	}
}

// relBelow is rel's path below root ("" when they are the same).
func relBelow(root, rel string) string {
	if root == rel {
		return ""
	}
	if root == "." {
		return rel
	}
	return strings.TrimPrefix(rel, root+"/")
}

// vfsGitDir resolves dir (VOLUME:PATH or a POSIX path) to a writable
// volume and makes the directory.
func vfsGitDir(ctx context.Context, env Env, dir string) (vfs.Volume, string, string, error) {
	volName, rel, isRoot, err := resolveShellPath(env, dir)
	if err != nil {
		return nil, "", "", err
	}
	if isRoot || rel == "." && volName == "" {
		return nil, "", "", fmt.Errorf("%s: %w", dir, vfs.ErrReadOnly)
	}
	vol, err := env.FS.Open(ctx, volName)
	if err != nil {
		return nil, "", "", err
	}
	if !vfs.IsWritable(vol) {
		return nil, "", "", fmt.Errorf("%s: %w", dir, vfs.ErrReadOnly)
	}
	if err := vfsMkdirAll(vol, vol.(vfs.Writable), rel); err != nil {
		return nil, "", "", err
	}
	return vol, rel, volName, nil
}
