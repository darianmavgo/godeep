package kernel

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"time"

	"godeep/apps/wasm"
)

// orbitShow is the Stage page: the orbit module from godeep.db, run by
// wazero, with each frame written where the native UI can draw it.
type orbitShow struct {
	mu      sync.Mutex
	on      bool
	gen     int
	cancel  context.CancelFunc
	uri     string
	caption string
	err     string
}

var orbit orbitShow

func (o *orbitShow) snapshot() (uri, caption string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err != "" {
		return "", o.err
	}
	if o.caption == "" {
		return "", "wazero is compiling orbit from godeep.db…"
	}
	return o.uri, o.caption
}

func (o *orbitShow) stop() {
	o.mu.Lock()
	o.gen++
	cancel := o.cancel
	o.on = false
	o.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *hostIPCService) startOrbit() {
	if s.proc == nil {
		orbit.mu.Lock()
		orbit.err = "orbit: no process"
		orbit.mu.Unlock()
		return
	}
	orbit.mu.Lock()
	if orbit.on {
		orbit.mu.Unlock()
		return
	}
	orbit.on = true
	orbit.err = ""
	orbit.gen++
	gen := orbit.gen
	orbit.mu.Unlock()

	if !s.proc.Go(func(pctx context.Context) {
		playCtx, stop := context.WithCancel(pctx)
		orbit.mu.Lock()
		if orbit.gen != gen {
			orbit.mu.Unlock()
			stop()
			return
		}
		orbit.cancel = stop
		orbit.mu.Unlock()
		defer func() {
			stop()
			orbit.mu.Lock()
			if orbit.gen == gen {
				orbit.on = false
				orbit.cancel = nil
			}
			orbit.mu.Unlock()
		}()
		s.runOrbit(playCtx, gen)
	}) {
		orbit.mu.Lock()
		if orbit.gen == gen {
			orbit.on = false
			orbit.err = "orbit: the process is not running"
		}
		orbit.mu.Unlock()
	}
}

func (s *hostIPCService) runOrbit(ctx context.Context, gen int) {
	st, err := s.openSettings(ctx)
	if err != nil {
		orbit.fail(gen, err.Error())
		return
	}
	if err := wasm.Seed(ctx, st); err != nil {
		orbit.fail(gen, err.Error())
		return
	}
	app, ok, err := st.WasmApp(ctx, wasm.Orbit)
	if err != nil || !ok {
		if err == nil {
			err = fmt.Errorf("no %s row in wasm_app", wasm.Orbit)
		}
		orbit.fail(gen, err.Error())
		return
	}
	dir := filepath.Join(os.TempDir(), "godeep-orbit")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		orbit.fail(gen, err.Error())
		return
	}
	var keep []string
	err = wasm.Play(ctx, app.Wasm, wasm.Config{Name: wasm.Orbit}, func(f wasm.Frame) error {
		uri, err := writeOrbitFrame(dir, f)
		if err != nil {
			return err
		}
		keep = append(keep, filepath.FromSlash(trimFileURI(uri)))
		if len(keep) > 2 {
			os.Remove(keep[0])
			keep = keep[1:]
		}
		orbit.mu.Lock()
		if orbit.gen == gen {
			orbit.uri = uri
			orbit.caption = fmt.Sprintf("frame %d · %dx%d · wazero · wasm_app/orbit", f.N, f.W, f.H)
		}
		orbit.mu.Unlock()
		sharedNotes.set("app", "orbit · wazero")
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
			return nil
		}
	})
	if err != nil && ctx.Err() == nil {
		orbit.fail(gen, err.Error())
	}
}

func (o *orbitShow) fail(gen int, msg string) {
	o.mu.Lock()
	if o.gen != gen {
		o.mu.Unlock()
		return
	}
	same := o.err == msg
	o.err = msg
	o.caption = msg
	o.mu.Unlock()
	if !same {
		sharedNotes.set("app", msg)
	}
}

func writeOrbitFrame(dir string, f wasm.Frame) (string, error) {
	img := image.NewRGBA(image.Rect(0, 0, f.W, f.H))
	if len(f.RGBA) < len(img.Pix) {
		return "", fmt.Errorf("orbit: short frame %d", len(f.RGBA))
	}
	copy(img.Pix, f.RGBA)
	path := filepath.Join(dir, fmt.Sprintf("f-%d.png", f.N))
	w, err := os.Create(path)
	if err != nil {
		return "", err
	}
	err = png.Encode(w, img)
	w.Close()
	if err != nil {
		return "", err
	}
	return fileURI(path), nil
}

func fileURI(path string) string {
	p := filepath.ToSlash(path)
	if len(p) >= 2 && p[1] == ':' {
		p = "/" + p
	}
	return "file://" + p
}

func trimFileURI(uri string) string {
	const p = "file://"
	if len(uri) > len(p) && uri[:len(p)] == p {
		uri = uri[len(p):]
	}
	if len(uri) >= 3 && uri[0] == '/' && uri[2] == ':' {
		uri = uri[1:]
	}
	return uri
}
