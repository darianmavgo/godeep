package devtools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/settings"
)

// Folder is a folder of the computer whose files the tools may read and write, such as one
// behind an os.Root. Names are those of io/fs; none may lead out of it.
type Folder interface {
	Stat(name string) (fs.FileInfo, error)
	ReadDir(name string) ([]fs.DirEntry, error)
	ReadFile(name string) ([]byte, error)
	WriteFile(name string, data []byte, mode fs.FileMode) error // a whole new one
	Mkdir(name string, mode fs.FileMode) error
	Remove(name string) error
	RemoveAll(name string) error
	Rename(from, to string) error
}

// Folders is how the tools come to the folders of local overrides and of the workspace
// (Chromium's DevToolsFileHelper).
type Folders struct {
	// Pick has the person choose a folder; done is told its path, "" if they changed their
	// mind. Allow then asks them whether the tools may read and write everything in it.
	// done may be called on any goroutine.
	Pick  func(done func(path string))
	Allow func(path string, done func(yes bool))
	Open  func(path string) (Folder, error)
	// Path is where name of the folder at path is, as the system writes it.
	Path func(folder, name string) string
	// Go runs fn on a goroutine of its own, until its context ends.
	Go func(fn func(context.Context))
}

// openFolder is one that the frontend knows.
type openFolder struct {
	Folder
	path, kind string
	skipped    []string // from searches
	seen       map[string]stamp
}

type stamp struct {
	at   time.Time
	size int64
}

func (f *Frontend) keptFolders() settings.Table[string] {
	return settings.ForPackage[string](f.store, "godeep/pkg/web/devtools/folders")
}

// loadFolders tells the frontend of the folders that the person allowed before.
func (f *Frontend) loadFolders() {
	l := []any{}
	if f.win.Folders != nil && f.store != nil {
		m, err := f.keptFolders().Map(context.Background())
		if err != nil {
			log.Printf("devtools: folders: %v", err)
		}
		for _, at := range slices.Sorted(maps.Keys(m)) {
			if d := f.openFolder(at, m[at]); d != nil {
				l = append(l, d)
			}
		}
	}
	f.tell("fileSystemsLoaded", l)
}

// openFolder is what the frontend is told of the folder at path, nil if it isn't there.
func (f *Frontend) openFolder(at, kind string) map[string]any {
	d, err := f.win.Folders.Open(at)
	if err != nil {
		log.Printf("devtools: a folder: %v", err)
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.folders == nil {
		f.folders = map[string]*openFolder{}
	}
	f.lastFolder++
	name := "devtools_devtools_0:Isolated_" + strconv.Itoa(f.lastFolder)
	f.folders[name] = &openFolder{Folder: d, path: at, kind: kind}
	if !f.watching && f.win.Folders.Go != nil {
		f.watching = true
		f.win.Folders.Go(f.watchFolders)
	}
	return map[string]any{"type": kind, "fileSystemName": name, "rootURL": "filesystem:devtools://devtools/isolated/" + strconv.Itoa(f.lastFolder) + "/<root>/", "fileSystemPath": at}
}

func (f *Frontend) addFolder(kind string) {
	if f.win.Folders == nil {
		f.tell("fileSystemAdded", "<selection cancelled>")
		return
	}
	f.win.Folders.Pick(func(at string) {
		if at == "" {
			f.tell("fileSystemAdded", "<selection cancelled>")
			return
		}
		f.removeFolder(at)
		f.win.Folders.Allow(at, func(yes bool) {
			if !yes {
				f.tell("fileSystemAdded", "<permission denied>")
				return
			}
			d := f.openFolder(at, kind)
			if d == nil {
				f.tell("fileSystemAdded", "<illegal path>")
				return
			}
			if f.store != nil {
				if err := f.keptFolders().Put(context.Background(), at, kind); err != nil {
					log.Printf("devtools: folders: %v", err)
				}
			}
			f.tell("fileSystemAdded", "", d)
		})
	})
}

// removeFolder forgets the folder at path. Its files stay.
func (f *Frontend) removeFolder(at string) {
	f.mu.Lock()
	had := false
	for name, d := range f.folders {
		if d.path == at {
			had = true
			delete(f.folders, name)
		}
	}
	f.mu.Unlock()
	if !had {
		return
	}
	if f.store != nil {
		if err := f.keptFolders().Delete(context.Background(), at); err != nil {
			log.Printf("devtools: folders: %v", err)
		}
	}
	f.tell("fileSystemRemoved", at)
}

func (f *Frontend) closeFolders() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.folders, f.foldersShut = nil, true
}

// folderAt is the folder that the frontend names by its path.
func (f *Frontend) folderAt(at string) *openFolder {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, d := range f.folders {
		if d.path == at {
			return d
		}
	}
	return nil
}

// fileCall does what the script of hostScript asks for a file system: its name, what to
// do, a path that begins with "/", and more by what it is.
func (f *Frontend) fileCall(text string) string {
	var a []string
	if err := json.Unmarshal([]byte(text), &a); err != nil || len(a) < 3 {
		return fileError(fs.ErrInvalid)
	}
	f.mu.Lock()
	d := f.folders[a[0]]
	f.mu.Unlock()
	if d == nil {
		return fileError(fs.ErrNotExist)
	}
	out, err := d.do(a[1], strings.TrimPrefix(a[2], "/"), a[3:])
	if err != nil {
		return fileError(err)
	}
	b, err := json.Marshal(map[string]any{"value": out})
	if err != nil {
		return fileError(err)
	}
	return string(b)
}

var (
	errThere = errors.New("InvalidModificationError: An attempt was made to create a file or directory where an element already exists.")
	errKind  = errors.New("TypeMismatchError: The path supplied exists, but was not an entry of requested type.")
	errRoot  = errors.New("InvalidModificationError: The object can not be modified in this way.")
)

// fileError is a DOMException in what the script gets.
func fileError(err error) string {
	text := err.Error()
	switch {
	case errors.Is(err, errThere), errors.Is(err, errKind), errors.Is(err, errRoot):
	case errors.Is(err, fs.ErrNotExist):
		text = "NotFoundError: A requested file or directory could not be found at the time an operation was processed."
	default:
		log.Printf("devtools: a file: %v", err)
		text = "NoModificationAllowedError: An attempt was made to write to a file or directory which could not be modified due to the state of the underlying filesystem."
	}
	name, message, _ := strings.Cut(text, ": ")
	b, _ := json.Marshal(map[string]string{"name": name, "message": message})
	return string(b)
}

func (d *openFolder) do(what, name string, more []string) (any, error) {
	if name == "" {
		name = "."
	}
	if !fs.ValidPath(name) {
		return nil, fs.ErrNotExist
	}
	arg := func(i int) string {
		if i < len(more) {
			return more[i]
		}
		return ""
	}
	switch what {
	case "get": // a file or a folder ("dir"), made if need be ("create"), and new ("exclusive")
		dir := arg(0) == "dir"
		st, err := d.Stat(name)
		switch {
		case err == nil && arg(1) == "exclusive":
			return nil, errThere
		case err == nil && st.IsDir() != dir:
			return nil, errKind
		case err == nil:
			return nil, nil
		case !errors.Is(err, fs.ErrNotExist) || arg(1) == "":
			return nil, err
		case dir:
			return nil, d.Mkdir(name, 0o777)
		}
		return nil, d.WriteFile(name, nil, 0o666)
	case "stat":
		st, err := d.Stat(name)
		if err != nil {
			return nil, err
		}
		return []any{st.ModTime().UnixMilli(), st.Size()}, nil
	case "list":
		l, err := d.ReadDir(name)
		if err != nil {
			return nil, err
		}
		out := make([]any, 0, len(l))
		for _, e := range l {
			if e.Type()&^fs.ModeDir == 0 { // links could lead elsewhere
				out = append(out, []any{e.Name(), e.IsDir()})
			}
		}
		return out, nil
	case "read":
		st, err := d.Stat(name)
		if err != nil {
			return nil, err
		}
		b, err := d.ReadFile(name)
		return []any{st.ModTime().UnixMilli(), b}, err
	case "write":
		var b []byte
		if err := json.Unmarshal([]byte(`"`+arg(0)+`"`), &b); err != nil {
			return nil, err
		}
		if _, err := d.Stat(name); err != nil {
			return nil, err
		}
		return nil, d.WriteFile(name, b, 0o666)
	case "move":
		to := strings.TrimPrefix(arg(0), "/")
		if name == "." || !fs.ValidPath(to) || to == "." {
			return nil, errRoot
		}
		return nil, d.Rename(name, to)
	case "remove":
		if name == "." {
			return nil, errRoot
		}
		if arg(0) == "all" {
			return nil, d.RemoveAll(name)
		}
		return nil, d.Remove(name)
	}
	return nil, fs.ErrInvalid
}

// index is told which folders not to search in. There is no index: searches read the files.
func (f *Frontend) index(id int, at, skipped string) {
	if d := f.folderAt(at); d != nil {
		var l []string
		_ = json.Unmarshal([]byte(skipped), &l)
		f.mu.Lock()
		d.skipped = l
		f.mu.Unlock()
		f.tell("indexingTotalWorkCalculated", id, at, 1)
		f.tell("indexingWorked", id, at, 1)
	}
	f.tell("indexingDone", id, at)
}

// searchMost is how large a file may be that is searched.
const searchMost = 32 << 20

// search tells which files of the folder at path may have query. The frontend looks itself
// where, and whether the case matters.
func (f *Frontend) search(id int, at, query string) {
	d := f.folderAt(at)
	if d == nil || f.win.Folders.Go == nil {
		f.tell("searchCompleted", id, at, []string{})
		return
	}
	f.mu.Lock()
	skipped := d.skipped
	f.mu.Unlock()
	f.win.Folders.Go(func(ctx context.Context) {
		found, want := []string{}, bytes.ToLower([]byte(query))
		_ = d.walk(ctx, ".", func(name string, dir bool, info func() (fs.FileInfo, error)) error {
			whole := f.win.Folders.Path(at, name)
			if dir {
				if slices.Contains(skipped, strings.TrimRight(whole, `/\`)) || slices.Contains(skipped, whole+"/") {
					return fs.SkipDir
				}
				return nil
			}
			if st, err := info(); err != nil || st.Size() > searchMost {
				return nil
			}
			b, err := d.ReadFile(name)
			if err == nil && bytes.IndexByte(b, 0) < 0 && bytes.Contains(bytes.ToLower(b), want) {
				found = append(found, whole)
			}
			return nil
		})
		f.tell("searchCompleted", id, at, found)
	})
}

// walk goes through all files below name, but for links.
func (d *openFolder) walk(ctx context.Context, name string, each func(name string, dir bool, info func() (fs.FileInfo, error)) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	l, err := d.ReadDir(name)
	if err != nil {
		return nil // it may be gone, or not for us
	}
	for _, e := range l {
		if e.Type()&^fs.ModeDir != 0 {
			continue
		}
		at := path.Join(name, e.Name())
		err := each(at, e.IsDir(), e.Info)
		if errors.Is(err, fs.SkipDir) {
			continue
		}
		if err == nil && e.IsDir() {
			err = d.walk(ctx, at, each)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// watchLeast is the least time between two looks at the folders. Large ones are looked at
// less often.
const watchLeast = time.Second

// watchFolders tells the frontend what others change in the folders, as Chromium's
// DevToolsFileWatcher does.
func (f *Frontend) watchFolders(ctx context.Context) {
	wait := watchLeast
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		f.mu.Lock()
		l, shut := slices.Collect(maps.Values(f.folders)), f.foldersShut
		f.mu.Unlock()
		if shut {
			return
		}
		start := time.Now()
		changed, added, removed := []string{}, []string{}, []string{}
		for _, d := range l {
			now := map[string]stamp{}
			if d.walk(ctx, ".", func(name string, dir bool, info func() (fs.FileInfo, error)) error {
				if st, err := info(); !dir && err == nil {
					now[name] = stamp{st.ModTime(), st.Size()}
				}
				return nil
			}) != nil {
				return
			}
			was := d.seen
			if d.seen = now; was == nil {
				continue
			}
			for name, s := range now {
				if old, ok := was[name]; !ok {
					added = append(added, f.win.Folders.Path(d.path, name))
				} else if old != s {
					changed = append(changed, f.win.Folders.Path(d.path, name))
				}
			}
			for name := range was {
				if _, ok := now[name]; !ok {
					removed = append(removed, f.win.Folders.Path(d.path, name))
				}
			}
		}
		if len(changed)+len(added)+len(removed) > 0 {
			f.tell("fileSystemFilesChangedAddedRemoved", changed, added, removed)
		}
		wait = max(watchLeast, 20*time.Since(start))
	}
}

// fileScript is isolatedFileSystem of DevToolsHost: as much of the file system of 2012 as
// the frontend's IsolatedFileSystem uses, for a folder of the computer.
const fileScript = `(host) => {
  const ask = (...a) => {
    const r = JSON.parse(host("file", JSON.stringify(a)));
    if (r.name) throw new DOMException(r.message, r.name);
    return r.value;
  };
  const later = (work, done, failed) => {
    setTimeout(() => {
      let v;
      try { v = work(); } catch (e) { failed?.(e); return; }
      done?.(v);
    }, 0);
  };
  const types = { txt: "text/plain", html: "text/html", htm: "text/html", css: "text/css", js: "text/javascript", mjs: "text/javascript", json: "application/json", xml: "text/xml", csv: "text/csv", svg: "image/svg+xml", png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif", webp: "image/webp", avif: "image/avif", ico: "image/x-icon", pdf: "application/pdf", mp3: "audio/mpeg", mp4: "video/mp4", webm: "video/webm", woff: "font/woff", woff2: "font/woff2", ttf: "font/ttf", zip: "application/zip", wasm: "application/wasm" };
  const typeOf = (name) => { const t = /\.([^.]+)$/.exec(name)?.[1].toLowerCase(); return t && Object.hasOwn(types, t) ? types[t] : ""; };
  const join = (dir, name) => {
    const out = [];
    for (const c of (name.startsWith("/") ? name : dir + "/" + name).split("/")) {
      if (c === "" || c === ".") continue;
      if (c === "..") out.pop(); else out.push(c);
    }
    return "/" + out.join("/");
  };
  class Entry {
    constructor(system, path, dir) {
      this.filesystem = system;
      this.fullPath = path;
      this.name = path.slice(path.lastIndexOf("/") + 1);
      this.isDirectory = dir;
      this.isFile = !dir;
    }
    getMetadata(done, failed) {
      later(() => { const [at, size] = ask(this.filesystem.name, "stat", this.fullPath); return { modificationTime: new Date(at), size: this.isDirectory ? 0 : size }; }, done, failed);
    }
    getParent(done, failed) { later(() => new Folder(this.filesystem, join(this.fullPath, ".."), true), done, failed); }
    remove(done, failed) { later(() => { ask(this.filesystem.name, "remove", this.fullPath, ""); }, done, failed); }
    moveTo(dir, name, done, failed) {
      later(() => {
        const to = join(dir.fullPath, name || this.name);
        ask(this.filesystem.name, "move", this.fullPath, to);
        return new this.constructor(this.filesystem, to, this.isDirectory);
      }, done, failed);
    }
    toURL() { return this.filesystem.address + this.fullPath.slice(1).split("/").map(encodeURIComponent).join("/"); }
  }
  class File1 extends Entry {
    file(done, failed) {
      later(() => {
        const [at, data] = ask(this.filesystem.name, "read", this.fullPath);
        return new File([Uint8Array.fromBase64(data ?? "")], this.name, { lastModified: at, type: typeOf(this.name) });
      }, done, failed);
    }
    createWriter(done, failed) {
      // The frontend writes the whole file and then cuts it to that length.
      const writer = { error: null, onerror: null, onwriteend: null };
      const end = (e) => { if (e) { writer.error = e; writer.onerror?.(e); } writer.onwriteend?.(); };
      writer.write = (blob) => {
        blob.bytes().then((b) => { ask(this.filesystem.name, "write", this.fullPath, b.toBase64()); }).then(() => end(), end);
      };
      writer.truncate = (size) => {
        later(() => {
          const b = Uint8Array.fromBase64(ask(this.filesystem.name, "read", this.fullPath)[1] ?? "");
          if (b.length === size) return;
          const cut = new Uint8Array(size);
          cut.set(b.subarray(0, size));
          ask(this.filesystem.name, "write", this.fullPath, cut.toBase64());
        }, () => end(), end);
      };
      later(() => { ask(this.filesystem.name, "stat", this.fullPath); return writer; }, done, failed);
    }
  }
  class Folder extends Entry {
    get(path, flags, dir, done, failed) {
      later(() => {
        const at = join(this.fullPath, path ?? "");
        ask(this.filesystem.name, "get", at, dir ? "dir" : "", flags?.create ? (flags.exclusive ? "exclusive" : "create") : "");
        return new (dir ? Folder : File1)(this.filesystem, at, dir);
      }, done, failed);
    }
    getFile(path, flags, done, failed) { this.get(path, flags, false, done, failed); }
    getDirectory(path, flags, done, failed) { this.get(path, flags, true, done, failed); }
    removeRecursively(done, failed) { later(() => { ask(this.filesystem.name, "remove", this.fullPath, "all"); }, done, failed); }
    createReader() {
      let read = false;
      return { readEntries: (done, failed) => {
        later(() => {
          if (read) return [];
          read = true;
          return ask(this.filesystem.name, "list", this.fullPath).map(([name, dir]) => new (dir ? Folder : File1)(this.filesystem, join(this.fullPath, name), dir));
        }, done, failed);
      } };
    }
  }
  return (name, address) => {
    const system = { name, address };
    system.root = new Folder(system, "/", true);
    return system;
  };
}`
