package gomiumgio

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"log"
	"path/filepath"
	"sync"

	"godeep/pkg/settings"
)

// toolsFiles are the files that the developer tools save, as Chromium's DevToolsFileHelper
// has them: a HAR, a heap snapshot, a script that was changed. Each has a name of the
// tools' own, its address, by which they add to it later.
type toolsFiles struct {
	of   *Tab
	mu   sync.Mutex
	work []func(context.Context) // is done one after another
	busy bool

	at    map[string]string       // where the person said that a file goes, by address
	parts map[string]DownloadFile // that goes on, where nobody is asked
}

// lastSaved is the folder of the last file of any window.
var lastSaved struct {
	sync.Mutex
	dir string
}

func (f *toolsFiles) do(fn func(context.Context)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.work = append(f.work, fn); f.busy {
		return
	}
	f.busy = true
	f.of.opt.Go("gomium-devtools", func() {
		for {
			f.mu.Lock()
			if len(f.work) == 0 {
				f.busy = false
				f.mu.Unlock()
				return
			}
			fn := f.work[0]
			f.work = f.work[1:]
			f.mu.Unlock()
			fn(f.of.ctx)
		}
	})
}

// kept is where files went, by the MD5 of their addresses (devtools.edited_files).
func (f *toolsFiles) kept() settings.Table[string] {
	return settings.ForPackage[string](f.of.opt.Store, "github.com/darianmavgo/gomium/web/devtools/files")
}

func addressKey(address string) string {
	sum := md5.Sum([]byte(address))
	return hex.EncodeToString(sum[:])
}

// save writes a new file. done is told where it is, "" if the person changed their mind.
// ask has them say where it goes though they have said it before.
func (f *toolsFiles) save(address string, data []byte, ask bool, done func(path string)) {
	f.do(func(ctx context.Context) {
		path, err := f.write(ctx, address, data, ask)
		if err != nil {
			log.Printf("gomium: a file of the developer tools: %v", err)
			path = ""
		}
		done(path)
	})
}

func (f *toolsFiles) write(ctx context.Context, address string, data []byte, ask bool) (string, error) {
	name := downloadFilename("", "", address, "")
	if f.of.opt.SaveAs == nil {
		return f.keep(ctx, address, name, data)
	}
	path := f.at[address]
	if path == "" || ask {
		if f.of.opt.Store != nil {
			path, _, _ = f.kept().Get(ctx, addressKey(address))
		}
		if path == "" {
			lastSaved.Lock()
			path = filepath.Join(lastSaved.dir, name)
			lastSaved.Unlock()
		}
		var err error
		if path, err = f.of.opt.SaveAs(ctx, path); path == "" || err != nil {
			return "", err
		}
		lastSaved.Lock()
		lastSaved.dir = filepath.Dir(path)
		lastSaved.Unlock()
		if f.at == nil {
			f.at = map[string]string{}
		}
		f.at[address] = path
		if f.of.opt.Store != nil {
			if err := f.kept().Put(ctx, addressKey(address), path); err != nil {
				log.Printf("gomium: %v", err)
			}
		}
	}
	return path, f.of.opt.WriteFile(ctx, path, data, false)
}

// keep saves a file among the downloads. One without anything in it goes on: more comes.
func (f *toolsFiles) keep(ctx context.Context, address, name string, data []byte) (string, error) {
	if len(data) > 0 || f.of.opt.CreateDownload == nil {
		if f.of.opt.SaveDownload == nil {
			return "", errPlace
		}
		return f.of.opt.SaveDownload(ctx, name, data)
	}
	d, err := f.of.opt.CreateDownload(ctx, name)
	if err != nil {
		return "", err
	}
	if was := f.parts[address]; was != nil {
		was.Drop()
	}
	if f.parts == nil {
		f.parts = map[string]DownloadFile{}
	}
	f.parts[address] = d
	return name, nil
}

// add writes more at the end of a file. As in Chromium done isn't called if there is none.
func (f *toolsFiles) add(address string, data []byte, done func()) {
	f.do(func(ctx context.Context) {
		var err error
		if d, path := f.parts[address], f.at[address]; d != nil {
			_, err = d.Write(data)
		} else if path != "" {
			err = f.of.opt.WriteFile(ctx, path, data, true)
		} else {
			return
		}
		if err != nil {
			log.Printf("gomium: a file of the developer tools: %v", err)
		}
		done()
	})
}

// end says that nothing more comes for a file.
func (f *toolsFiles) end(address string) {
	f.do(func(context.Context) {
		if d := f.parts[address]; d != nil {
			delete(f.parts, address)
			if _, err := d.Keep(); err != nil {
				log.Printf("gomium: a file of the developer tools: %v", err)
			}
		}
	})
}

// close drops what isn't whole.
func (f *toolsFiles) close() {
	f.do(func(context.Context) {
		for _, d := range f.parts {
			d.Drop()
		}
		f.parts = nil
	})
}
