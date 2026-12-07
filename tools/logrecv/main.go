// Command logrecv receives real-time text logs, goroutine stacks, and MJPEG
// screen frames from godeep's debugd over HTTP, saves rotated copies to
// bin/debug-logs/<timestamp>/, and serves a live web dashboard.
//
// Usage:
//
//	go run ./tools/logrecv [-ingest :5642] [-ui :5643] [-out bin/debug-logs]
package logrecv

import (
	_ "embed"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type state struct {
	mu         sync.Mutex
	outDir     string
	maxVideo   int64
	videoSeg   int
	videoSize  int64
	photoIdx   int
	maxPhotos  int
	lastFrame  []byte
	lastStacks string
	lastSeen   time.Time
	logTail    []byte
	frameSubs  map[chan []byte]struct{}
	logSubs    map[chan string]struct{}
}

func newState(outDir string, maxPhotos int, maxVideo int64) *state {
	sessionDir := filepath.Join(outDir, time.Now().Format("20060102-150405"))
	_ = os.MkdirAll(filepath.Join(sessionDir, "photos"), 0755)
	return &state{
		outDir:    sessionDir,
		maxPhotos: maxPhotos,
		maxVideo:  maxVideo,
		frameSubs: map[chan []byte]struct{}{},
		logSubs:   map[chan string]struct{}{},
	}
}

func (s *state) ingestLog(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastSeen = time.Now()
	s.logTail = append(s.logTail, b...)
	if len(s.logTail) > 128<<10 {
		s.logTail = s.logTail[len(s.logTail)-128<<10:]
	}
	f, err := os.OpenFile(filepath.Join(s.outDir, "text.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err == nil {
		_, _ = f.Write(b)
		f.Close()
	}
	msg := string(b)
	for ch := range s.logSubs {
		select {
		case ch <- msg:
		default:
		}
	}
}

func (s *state) ingestStacks(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastSeen = time.Now()
	s.lastStacks = string(b)
	_ = os.WriteFile(filepath.Join(s.outDir, "stacks.log"), b, 0644)
}

func (s *state) ingestFrame(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastSeen = time.Now()
	s.lastFrame = append([]byte(nil), b...)

	// Save photo ring.
	photoPath := filepath.Join(s.outDir, "photos", fmt.Sprintf("%04d.jpg", s.photoIdx%s.maxPhotos))
	s.photoIdx++
	_ = os.WriteFile(photoPath, b, 0644)

	// Append to dual-segment MJPEG ring.
	if s.videoSize+int64(len(b)) > s.maxVideo {
		s.videoSeg = 1 - s.videoSeg
		s.videoSize = 0
		_ = os.Remove(filepath.Join(s.outDir, fmt.Sprintf("video-%d.mjpeg", s.videoSeg)))
	}
	vf, err := os.OpenFile(filepath.Join(s.outDir, fmt.Sprintf("video-%d.mjpeg", s.videoSeg)), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err == nil {
		n, _ := vf.Write(b)
		s.videoSize += int64(n)
		vf.Close()
	}

	for ch := range s.frameSubs {
		select {
		case ch <- s.lastFrame:
		default:
		}
	}
}

func Main() {
	ingestAddr := flag.String("ingest", "0.0.0.0:5642", "ingest listen address for godeep debugd")
	uiAddr := flag.String("ui", "127.0.0.1:5643", "live web dashboard listen address")
	outDir := flag.String("out", "bin/debug-logs", "directory for rotated debug logs")
	flag.Parse()

	st := newState(*outDir, 100, 64<<20)

	ingestMux := http.NewServeMux()
	ingestMux.HandleFunc("/ingest/log", func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st.ingestLog(b)
		w.WriteHeader(http.StatusNoContent)
	})
	ingestMux.HandleFunc("/ingest/stacks", func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st.ingestStacks(b)
		w.WriteHeader(http.StatusNoContent)
	})
	ingestMux.HandleFunc("/ingest/frame", func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st.ingestFrame(b)
		w.WriteHeader(http.StatusNoContent)
	})

	uiMux := http.NewServeMux()
	uiMux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, dashboardHTML)
	})
	uiMux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/x-icon")
		w.Write(faviconICO)
	})
	uiMux.HandleFunc("/live.mjpeg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
		flusher, _ := w.(http.Flusher)
		ch := make(chan []byte, 4)
		st.mu.Lock()
		st.frameSubs[ch] = struct{}{}
		initFrame := st.lastFrame
		st.mu.Unlock()
		defer func() {
			st.mu.Lock()
			delete(st.frameSubs, ch)
			st.mu.Unlock()
		}()
		writeFrame := func(f []byte) bool {
			if len(f) == 0 {
				return true
			}
			_, err := fmt.Fprintf(w, "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(f))
			if err != nil {
				return false
			}
			if _, err := w.Write(f); err != nil {
				return false
			}
			_, _ = io.WriteString(w, "\r\n")
			if flusher != nil {
				flusher.Flush()
			}
			return true
		}
		if !writeFrame(initFrame) {
			return
		}
		for {
			select {
			case <-r.Context().Done():
				return
			case f := <-ch:
				if !writeFrame(f) {
					return
				}
			}
		}
	})
	uiMux.HandleFunc("/logs", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		b := append([]byte(nil), st.logTail...)
		st.mu.Unlock()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write(b)
	})
	uiMux.HandleFunc("/stacks", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		s := st.lastStacks
		st.mu.Unlock()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, s)
	})

	go func() {
		log.Printf("logrecv: live dashboard at http://%s (saving to %s)", *uiAddr, st.outDir)
		if err := http.ListenAndServe(*uiAddr, uiMux); err != nil {
			log.Fatal(err)
		}
	}()

	log.Printf("logrecv: ingest listening on %s", *ingestAddr)
	if err := http.ListenAndServe(*ingestAddr, ingestMux); err != nil {
		log.Fatal(err)
	}
}

// faviconICO is godeep's logo (tools/mklogo, make logo).
//
//go:embed favicon.ico
var faviconICO []byte

const dashboardHTML = `<!doctype html>
<html><head><meta charset="utf-8"><title>godeep Live Debug</title><link rel="icon" href="/favicon.ico">
<style>
body { background:#1a1b26; color:#c0caf5; font-family:ui-monospace,monospace; margin:16px; }
h1 { color:#7aa2f7; font-size:18px; }
.grid { display:grid; grid-template-columns:1fr 1fr; gap:16px; }
img { width:100%; border:1px solid #414868; background:#16161e; min-height:240px; }
pre { background:#16161e; border:1px solid #414868; padding:10px; height:360px; overflow:auto; font-size:12px; }
</style></head><body>
<h1>godeep Live Debug Receiver</h1>
<div class="grid">
  <div><h3>Live Screen (MJPEG)</h3><img src="/live.mjpeg" alt="Waiting for frames..."></div>
  <div><h3>Text Log (dmesg)</h3><pre id="logs">Waiting for logs...</pre></div>
</div>
<h3>Latest Goroutine Stacks</h3>
<pre id="stacks">Waiting for stacks...</pre>
<script>
async function poll() {
  try {
    const l = await fetch('/logs').then(r => r.text());
    const el = document.getElementById('logs');
    if (l) { el.textContent = l; el.scrollTop = el.scrollHeight; }
    const s = await fetch('/stacks').then(r => r.text());
    if (s) document.getElementById('stacks').textContent = s;
  } catch (e) {}
}
setInterval(poll, 1000);
poll();
</script></body></html>`
