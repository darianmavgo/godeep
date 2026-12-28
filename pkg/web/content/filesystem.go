package content

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"godeep/pkg/settings"
)

// The private files of a site, which its scripts have from
// navigator.storage.getDirectory. The script side is prelude/49_files.js.
//
// A path is the names from the root on, with "/" between them; the root is "".
// What webkitRequestFileSystem gives (49_filesystem.js) is apart from that, in
// "/temporary" and "/persistent", and the files of a bucket in "/bucket:name".

const (
	maxSiteFiles = 1 << 30   // of a site, where the size of the disk isn't known
	maxOpenFiles = 1 << 30   // of a site's files that are open: those are in memory
	maxSiteFile  = 950 << 20 // one, a value in SQLite
)

type siteFile struct {
	dir      bool
	id       string
	modified int64
	size     int64
	data     []byte
	read     bool // data is there
	changed  bool // since it was saved
}

type fileLock struct {
	page       *Page
	id         int
	path, mode string
}

type siteFiles struct {
	mu    sync.Mutex
	store *settings.Store
	ctx   context.Context
	name  string // of the origin
	disk  *diskRoom
	most  string // limits.site_files_megabytes
	files map[string]*siteFile
	locks []fileLock
	last  int
}

// fileHub has the files of every origin that uses them.
type fileHub struct {
	mu    sync.Mutex
	disk  diskRoom // for all that sites keep
	sites map[string]*siteFiles
}

func (h *fileHub) site(p *Page) (*siteFiles, error) { return h.siteOf(p, p.storageKey()) }

// siteOf has the files of any site of p's profile.
func (h *fileHub) siteOf(p *Page, key string) (*siteFiles, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.sites[key]; s != nil {
		return s, nil
	}
	s := &siteFiles{store: p.store, ctx: context.WithoutCancel(p.ctxOrBG()), name: key, disk: &h.disk, most: p.fetcher.Mode().Get("limits.site_files_megabytes"), files: map[string]*siteFile{}}
	if s.store != nil {
		list, err := s.store.WebFiles(s.ctx, s.name)
		if err != nil {
			return nil, fmt.Errorf("UnknownError:%w", err)
		}
		for _, f := range list {
			s.files[f.Path] = &siteFile{dir: f.Dir, id: newClientID(), modified: f.Modified, size: f.Size}
		}
	}
	if h.sites == nil {
		h.sites = map[string]*siteFiles{}
	}
	h.sites[key] = s
	return s, nil
}

// leave gives up what p has open.
func (h *fileHub) leave(p *Page) {
	h.mu.Lock()
	s := h.sites[p.storageKey()]
	h.mu.Unlock()
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.locks) - 1; i >= 0; i-- {
		if s.locks[i].page == p {
			_ = s.unlock(i)
		}
	}
}

var (
	errFileGone   = errors.New("NotFoundError:A requested file or directory could not be found at the time an operation was processed.")
	errFileKind   = errors.New("TypeMismatchError:The path supplied exists, but was not an entry of requested type.")
	errFileLocked = errors.New("NoModificationAllowedError:An attempt was made to modify an object where modifications are not allowed.")
	errFilesFull  = errors.New("QuotaExceededError:The operation failed because it would cause the application to exceed its storage quota.")
)

// under reports whether at is dir or in it.
func under(at, dir string) bool {
	if dir == "" {
		return !strings.HasPrefix(at, "/")
	}
	return at == dir || strings.HasPrefix(at, dir+"/")
}

func parentOf(at string) string {
	if d := path.Dir(at); d != "." {
		return d
	}
	return ""
}

func (s *siteFiles) at(p string, dir bool) (*siteFile, error) {
	if p == "" || p == "/" {
		return &siteFile{dir: true, id: "root"}, nil
	}
	f := s.files[p]
	if f == nil {
		return nil, errFileGone
	}
	if f.dir != dir {
		return nil, errFileKind
	}
	return f, nil
}

// load has f's data in memory.
func (s *siteFiles) load(p string, f *siteFile) error {
	if f.read || f.dir {
		return nil
	}
	if s.open(f)+f.size > maxOpenFiles {
		return errors.New("NotReadableError:Too much of the site's files is open.")
	}
	if s.store != nil {
		b, err := s.store.WebFileData(s.ctx, s.name, p)
		if err != nil {
			return fmt.Errorf("NotReadableError:%w", err)
		}
		f.data, f.size = b, int64(len(b))
	}
	f.read = true
	return nil
}

// save writes the files at these paths, after taking away those at gone.
func (s *siteFiles) save(gone []string, paths ...string) error {
	if s.store == nil {
		return nil
	}
	var list []settings.WebFile
	for _, p := range paths {
		if f := s.files[p]; f != nil {
			list = append(list, settings.WebFile{Path: p, Dir: f.dir, Modified: f.modified, Data: f.data})
		}
	}
	if err := s.store.SaveWebFiles(s.ctx, s.name, gone, list); err != nil {
		return fmt.Errorf("UnknownError:%w", err)
	}
	for _, p := range paths {
		if f := s.files[p]; f != nil {
			f.changed = false
		}
	}
	return nil
}

func (s *siteFiles) locked(at string) bool {
	return slices.ContainsFunc(s.locks, func(l fileLock) bool { return under(l.path, at) })
}

func (s *siteFiles) lock(p *Page, at, mode string) (int, error) {
	if _, err := s.at(at, false); err != nil {
		return 0, err
	}
	for _, l := range s.locks {
		if l.path == at && (l.mode != mode || mode == "exclusive" || mode == "readwrite") {
			return 0, errFileLocked
		}
	}
	s.last++
	s.locks = append(s.locks, fileLock{p, s.last, at, mode})
	return s.last, nil
}

func (s *siteFiles) unlock(i int) error {
	at := s.locks[i].path
	s.locks = slices.Delete(s.locks, i, i+1)
	f := s.files[at]
	if f == nil || s.locked(at) {
		return nil
	}
	var err error
	if f.changed {
		err = s.save(nil, at)
	}
	if err == nil && s.store != nil {
		f.data, f.read = nil, false // nobody has it open
	}
	return err
}

// open is how much of the site's files is in memory, besides f.
func (s *siteFiles) open(f *siteFile) (n int64) {
	for _, o := range s.files {
		if o != f {
			n += int64(len(o.data))
		}
	}
	return n
}

// room reports whether f may have n bytes, and takes them of the disk.
func (s *siteFiles) room(f *siteFile, n int64) bool {
	if n > maxSiteFile || s.open(f)+n > maxOpenFiles {
		return false
	}
	all := n
	for _, o := range s.files {
		if o != f {
			all += o.size
		}
	}
	return (n <= f.size || all <= s.disk.quota(s.ctx, s.store, s.name, s.most, maxSiteFiles)) && s.disk.take(s.ctx, s.store, n-f.size)
}

// resize makes f n bytes long, with zeros after what it had.
func (s *siteFiles) resize(f *siteFile, n int64) error {
	if n > f.size && !s.room(f, n) {
		return errFilesFull
	}
	if n <= int64(len(f.data)) {
		clear(f.data[n:]) // a later one that is longer reads zeros
		f.data = f.data[:n]
	} else {
		was := len(f.data)
		f.data = slices.Grow(f.data, int(n)-was)[:n]
		clear(f.data[was:])
	}
	f.size, f.modified, f.changed = n, time.Now().UnixMilli(), true
	return nil
}

func (s *siteFiles) remove(at string, all bool) error {
	if at != "" && s.files[at] == nil {
		return errFileGone
	}
	if s.locked(at) {
		return errFileLocked
	}
	var gone []string
	for p := range s.files {
		if under(p, at) {
			gone = append(gone, p)
		}
	}
	if at != "" && len(gone) > 1 && !all {
		return errors.New("InvalidModificationError:The object can not be modified in this way.")
	}
	for _, p := range gone {
		s.disk.take(s.ctx, s.store, -s.files[p].size)
		delete(s.files, p)
	}
	return s.save(gone)
}

func (s *siteFiles) move(from, to string) error {
	f := s.files[from]
	if f == nil {
		return errFileGone
	}
	if _, err := s.at(parentOf(to), true); err != nil {
		return err
	}
	if s.locked(from) || s.locked(to) {
		return errFileLocked
	}
	if from == to {
		return nil
	}
	if o := s.files[to]; under(to, from) || o != nil && (o.dir || f.dir) {
		return errors.New("InvalidModificationError:The object can not be modified in this way.")
	}
	var gone, now []string
	for p, f := range s.files {
		if under(p, from) {
			if err := s.load(p, f); err != nil {
				return err
			}
			gone = append(gone, p)
		}
	}
	for _, p := range gone {
		q := to + p[len(from):]
		s.files[q] = s.files[p]
		delete(s.files, p)
		now = append(now, q)
	}
	if err := s.save(gone, now...); err != nil {
		return err
	}
	s.forget(now...)
	return nil
}

// copy makes to a copy of from, with all that is in it.
func (s *siteFiles) copy(from, to string) error {
	if s.files[from] == nil {
		return errFileGone
	}
	if _, err := s.at(parentOf(to), true); err != nil {
		return err
	}
	if s.locked(from) || s.locked(to) {
		return errFileLocked
	}
	if under(to, from) || under(from, to) {
		return errors.New("InvalidModificationError:The object can not be modified in this way.")
	}
	var list []string
	for p := range s.files {
		if under(p, from) {
			list = append(list, p)
		}
	}
	slices.Sort(list)
	var now []string
	for _, p := range list {
		f, q := s.files[p], to+p[len(from):]
		if err := s.load(p, f); err != nil {
			return err
		}
		c := s.files[q]
		if c == nil {
			c = &siteFile{dir: f.dir, id: newClientID()}
		}
		if !s.room(c, f.size) {
			return errFilesFull
		}
		c.data, c.size, c.read, c.modified = slices.Clone(f.data), f.size, true, time.Now().UnixMilli()
		s.files[q] = c
		now = append(now, q)
		if err := s.save(nil, q); err != nil {
			return err
		}
		s.forget(p, q)
	}
	return nil
}

// forget drops the data of files that nobody has open and that are saved.
func (s *siteFiles) forget(paths ...string) {
	for _, p := range paths {
		if f := s.files[p]; f != nil && s.store != nil && !f.changed && !s.locked(p) {
			f.data, f.read = nil, false
		}
	}
}

// filesHost is what scripts ask about files. An error is a string that begins
// with "!".
func (p *Page) filesHost(a []any) any {
	v, err := p.filesCall(a)
	if err != nil {
		return "!" + err.Error()
	}
	return v
}

func (p *Page) filesCall(a []any) (any, error) {
	if p.files {
		return nil, errors.New("SecurityError:It was determined that certain files are unsafe for access within a Web application, or that too many calls are being made on file resources.")
	}
	if p.origin == "" || p.opaque {
		return nil, errors.New("SecurityError:Storage directory access is denied.")
	}
	if len(a) < 2 {
		return nil, nil
	}
	str := func(i int) string {
		if i < len(a) && a[i] != nil {
			return fmt.Sprint(a[i])
		}
		return ""
	}
	num := func(i int) int64 {
		if i < len(a) {
			return int64(toFloatAny(a[i]))
		}
		return 0
	}
	yes := func(i int) bool { return i < len(a) && a[i] == true }
	s, err := p.swHub().files.site(p)
	if err != nil {
		return nil, err
	}
	if !p.opaque && p.origin != "" {
		p.broadcast.sites.use(p.storageKey())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	at := str(1)
	open := func() (*siteFile, error) { // of a lock: path, lock
		id := int(num(2))
		if !slices.ContainsFunc(s.locks, func(l fileLock) bool { return l.id == id && l.path == at }) {
			return nil, errors.New("InvalidStateError:The access handle was already closed.")
		}
		f, err := s.at(at, false)
		if err == nil {
			err = s.load(at, f)
		}
		return f, err
	}
	switch a[0] {
	case "root":
		return true, nil
	case "get": // path, directory, create
		if _, err := s.at(parentOf(at), true); err != nil {
			return nil, err
		}
		f, err := s.at(at, yes(2))
		if err != errFileGone || !yes(3) {
			return nil, err
		}
		f = &siteFile{dir: yes(2), id: newClientID(), modified: time.Now().UnixMilli(), read: true}
		s.files[at] = f
		return nil, s.save(nil, at)
	case "list":
		if _, err := s.at(at, true); err != nil {
			return nil, err
		}
		out := [][]any{}
		for p, f := range s.files {
			if parentOf(p) == at {
				out = append(out, []any{path.Base(p), f.dir})
			}
		}
		slices.SortFunc(out, func(a, b []any) int { return strings.Compare(b[0].(string), a[0].(string)) }) // the last first, as Chromium has it (display_stack_ in obfuscated_file_util.cc)
		return jsonOf(out), nil
	case "id": // path, directory
		f, err := s.at(at, yes(2))
		if err != nil {
			return nil, err
		}
		return f.id, nil
	case "stat": // [whether it is a directory, the time, the size]
		f := s.files[at]
		if f == nil {
			return nil, errFileGone
		}
		return jsonOf([]any{f.dir, f.modified, f.size}), nil
	case "copy": // from, to
		return nil, s.copy(at, str(2))
	case "read": // the time, a space and the data
		f, err := s.at(at, false)
		if err == nil {
			err = s.load(at, f)
		}
		if err != nil {
			return nil, err
		}
		out := fmt.Sprint(f.modified, " ", base64.StdEncoding.EncodeToString(f.data))
		s.forget(at)
		return out, nil
	case "remove": // path, recursive
		return nil, s.remove(at, yes(2))
	case "move": // from, to
		return nil, s.move(at, str(2))
	case "lock": // path, mode
		return s.lock(p, at, str(2))
	case "unlock": // path, lock
		id := int(num(2))
		if i := slices.IndexFunc(s.locks, func(l fileLock) bool { return l.id == id }); i >= 0 {
			return nil, s.unlock(i)
		}
		return nil, nil
	case "replace": // path, lock, data
		f, err := open()
		if err != nil {
			return nil, err
		}
		b, _ := base64.StdEncoding.DecodeString(str(3))
		if !s.room(f, int64(len(b))) {
			return nil, errFilesFull
		}
		f.data, f.size, f.modified = b, int64(len(b)), time.Now().UnixMilli()
		return nil, s.save(nil, at)
	case "at": // path, lock, offset, length
		f, err := open()
		if err != nil {
			return nil, err
		}
		from := min(max(0, num(3)), f.size)
		return base64.StdEncoding.EncodeToString(f.data[from:min(f.size, from+max(0, num(4)))]), nil
	case "put": // path, lock, offset, data
		f, err := open()
		if err != nil {
			return nil, err
		}
		b, _ := base64.StdEncoding.DecodeString(str(4))
		from := max(0, num(3))
		if from > maxSiteFile {
			return nil, errFilesFull
		}
		if end := from + int64(len(b)); end > f.size {
			if err := s.resize(f, end); err != nil {
				return nil, err
			}
		}
		copy(f.data[from:], b)
		f.modified, f.changed = time.Now().UnixMilli(), true
		return nil, nil
	case "truncate": // path, lock, size
		f, err := open()
		if err != nil {
			return nil, err
		}
		if num(3) > maxSiteFile {
			return nil, errFilesFull
		}
		return nil, s.resize(f, max(0, num(3)))
	case "size":
		f, err := open()
		if err != nil {
			return nil, err
		}
		return float64(f.size), nil
	case "flush":
		f, err := open()
		if err != nil || !f.changed {
			return nil, err
		}
		return nil, s.save(nil, at)
	}
	return nil, nil
}
