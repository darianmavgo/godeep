// Command qlink is the dev-machine QUIC peer client for godeep's qlinkd (:5640).
//
// Usage:
//
//	go run ./tools/qlink 10.211.55.4:5640 exec "ps"
//	go run ./tools/qlink 10.211.55.4:5640 logs
//	go run ./tools/qlink 10.211.55.4:5640 shot bin/qlink-shot.jpg
//	go run ./tools/qlink 10.211.55.4:5640 view
//	go run ./tools/qlink 10.211.55.4:5640 demo
//	go run ./tools/qlink usb push bin/godeep-arm64/godeep-applem1.img -reboot
//	go run ./tools/qlink usb put LOCAL VOLUME:PATH
//
// "usb" is godeep on a USB-C cable (the Mac's gadget, dwc3.GadgetAddr):
// 169.254.15.15:5640.
//
// push puts a kernel in the Mac's latest boot slot (docs/mac/DevStation.md):
// gzipped to GODEEPDATA:/godeep/latest/Image.gz, with info.txt beside it
// (its bootargs line kept: tools/omarchy/native.sh -P reads it), then with
// -reboot reboots godeep, whose next boot loads it.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"godeep/pkg/qlink"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintf(os.Stderr, "usage: qlink HOST:PORT|usb <exec CMD... | logs | shot OUT.jpg | view | demo | put LOCAL VOLUME:PATH | push IMAGE [-reboot]>\n")
		os.Exit(2)
	}
	addr := os.Args[1]
	sub := os.Args[2]
	if addr == "usb" {
		addr = qlink.USBAddr
	}

	pc, err := net.ListenPacket("udp", ":0")
	if err != nil {
		fmt.Fprintf(os.Stderr, "qlink: listen udp: %v\n", err)
		os.Exit(1)
	}
	defer pc.Close()

	timeout := 15 * time.Second
	switch sub {
	case "view", "demo":
		timeout = 24 * time.Hour
	case "push", "put":
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var cfg qlink.ClientConfig
	if keyPath := os.Getenv("QLINK_KEY"); keyPath != "" {
		pemBytes, err := os.ReadFile(keyPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "qlink: read QLINK_KEY %s: %v\n", keyPath, err)
			os.Exit(1)
		}
		priv, err := qlink.ParseSSHPrivateKey(pemBytes)
		if err != nil {
			fmt.Fprintf(os.Stderr, "qlink: parse QLINK_KEY: %v\n", err)
			os.Exit(1)
		}
		cfg.ClientKey = priv
	}

	cl, err := qlink.DialWithConfig(ctx, pc, addr, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "qlink: dial %s: %v\n", addr, err)
		os.Exit(1)
	}
	defer cl.Close()

	switch sub {
	case "exec":
		if len(os.Args) < 4 {
			fmt.Fprintln(os.Stderr, "usage: qlink HOST:PORT exec CMD...")
			os.Exit(2)
		}
		out, err := cl.Exec(ctx, strings.Join(os.Args[3:], " "))
		if err != nil {
			fmt.Fprintf(os.Stderr, "qlink: exec: %v\n", err)
			os.Exit(1)
		}
		_, _ = os.Stdout.Write(out)
	case "logs":
		out, err := cl.Logs(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "qlink: logs: %v\n", err)
			os.Exit(1)
		}
		_, _ = os.Stdout.Write(out)
	case "shot":
		outPath := "bin/qlink-shot.jpg"
		if len(os.Args) >= 4 {
			outPath = os.Args[3]
		}
		frame, err := cl.Frame(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "qlink: frame: %v\n", err)
			os.Exit(1)
		}
		if len(frame) == 0 {
			fmt.Fprintln(os.Stderr, "qlink: empty frame")
			os.Exit(1)
		}
		if err := os.WriteFile(outPath, frame, 0644); err != nil {
			fmt.Fprintf(os.Stderr, "qlink: write %s: %v\n", outPath, err)
			os.Exit(1)
		}
		fmt.Printf("qlink: saved %s (%d bytes)\n", outPath, len(frame))
	case "put":
		if len(os.Args) != 5 {
			fmt.Fprintln(os.Stderr, "usage: qlink HOST:PORT put LOCAL VOLUME:PATH")
			os.Exit(2)
		}
		data, err := os.ReadFile(os.Args[3])
		if err == nil {
			err = cl.Put(ctx, os.Args[4], bytes.NewReader(data), int64(len(data)))
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "qlink: put: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("qlink: %s -> %s (%d bytes)\n", os.Args[3], os.Args[4], len(data))
	case "push":
		if err := push(ctx, cl, os.Args[3:]); err != nil {
			fmt.Fprintf(os.Stderr, "qlink: push: %v\n", err)
			os.Exit(1)
		}
	case "view":
		runViewer(ctx, cl, nil)
	case "demo":
		runDemo(ctx, cl)
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q (want exec, logs, shot, view, demo, put, push)\n", sub)
		os.Exit(2)
	}
}

// push puts a kernel Image (or Image.gz) in the latest slot and, with
// -reboot, reboots into it.
func push(ctx context.Context, cl *qlink.Client, args []string) error {
	reboot := false
	var file string
	for _, a := range args {
		switch {
		case a == "-reboot":
			reboot = true
		case file == "" && !strings.HasPrefix(a, "-"):
			file = a
		default:
			return fmt.Errorf("usage: push IMAGE [-reboot]")
		}
	}
	if file == "" {
		file = filepath.Join("bin", "godeep-arm64", "godeep-applem1.img")
	}
	img, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	st, err := os.Stat(file)
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	res, err := cl.Push(ctx, img, st.ModTime(), host)
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	fmt.Printf("qlink: %s -> %s: %d KB in %.1fs (%.1f MB/s)\n", file, qlink.SlotImage, res.Gzipped/1024, res.Took.Seconds(), float64(res.Gzipped)/res.Took.Seconds()/1e6)
	if !reboot {
		fmt.Println("qlink: the next boot of the latest slot runs it (qlink usb exec reboot)")
		return nil
	}
	fmt.Println("qlink: rebooting godeep")
	cl.Reboot(ctx)
	return nil
}

type captionState struct {
	mu    sync.Mutex
	lines []string
}

func (c *captionState) push(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	c.mu.Lock()
	c.lines = append(c.lines, line)
	if len(c.lines) > 3 {
		c.lines = c.lines[len(c.lines)-3:]
	}
	c.mu.Unlock()
}

func (c *captionState) last3() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, len(c.lines))
	copy(out, c.lines)
	return out
}

func runViewer(ctx context.Context, cl *qlink.Client, caps *captionState) {
	if caps == nil {
		caps = &captionState{}
	}
	// Background log poller so captions always show latest kernel logs too.
	go func() {
		var lastLen int
		t := time.NewTicker(1 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				b, err := cl.Logs(ctx)
				if err != nil || len(b) == lastLen {
					continue
				}
				lastLen = len(b)
				for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
					if l != "" {
						caps.push(l)
					}
				}
			}
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, viewerHTML)
	})
	mux.HandleFunc("/captions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(caps.last3())
	})
	mux.HandleFunc("/live.mjpeg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
		flusher, _ := w.(http.Flusher)
		t := time.NewTicker(200 * time.Millisecond) // 5 fps
		defer t.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-t.C:
				frame, err := cl.Frame(r.Context())
				if err != nil || len(frame) == 0 {
					continue
				}
				_, err = fmt.Fprintf(w, "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(frame))
				if err != nil {
					return
				}
				if _, err := w.Write(frame); err != nil {
					return
				}
				_, _ = io.WriteString(w, "\r\n")
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
	})

	addr := "127.0.0.1:5644"
	fmt.Printf("qlink viewer: http://%s (live QUIC video + 3-line captions)\n", addr)
	openBrowser("http://" + addr)
	_ = http.ListenAndServe(addr, mux)
}

func runDemo(ctx context.Context, cl *qlink.Client) {
	caps := &captionState{}
	go runViewer(ctx, cl, caps)
	time.Sleep(1 * time.Second)

	// 10 different commands typed visibly into the focused desktop terminal over QUIC.
	cmds := []string{
		"ps",
		"ls /",
		"mkdir /ram/qdemo",
		"echo hello-from-qlink > /ram/qdemo/a.txt",
		"cat /ram/qdemo/a.txt",
		"ls /ram/qdemo",
		"df",
		"lsdev",
		"uptime",
		"dmesg",
	}
	for i, cmd := range cmds {
		msg := fmt.Sprintf("[cmd %d/10] %s", i+1, cmd)
		fmt.Println(msg)
		caps.push(msg)
		if err := cl.Type(ctx, cmd+"\r"); err != nil {
			errMsg := fmt.Sprintf("  ERR: %v", err)
			fmt.Println(errMsg)
			caps.push(errMsg)
		}
		time.Sleep(900 * time.Millisecond)
	}

	// 5 visible window manipulations sent directly to godeep's desktop WM over QUIC.
	const modSuper byte = 0x08 // input.ModLGUI
	winOps := []struct {
		desc string
		code uint16
		mods byte
	}{
		{"[win 1/5] Open 2nd terminal (Super+Return)", 0x28, modSuper},
		{"[win 2/5] Flip horizontal/vertical split (Super+J)", 0x0d, modSuper},
		{"[win 3/5] Toggle tiling gaps (Super+G)", 0x0a, modSuper},
		{"[win 4/5] Open Mavgo Menu (Super+Space)", 0x2c, modSuper},
		{"[win 5/5] Dismiss menu & close 2nd terminal (Esc, Super+W)", 0x29, 0},
	}
	for i, op := range winOps {
		fmt.Println(op.desc)
		caps.push(op.desc)
		_ = cl.Key(ctx, op.code, op.mods)
		if i == 4 {
			time.Sleep(600 * time.Millisecond)
			_ = cl.Key(ctx, 0x1a, modSuper) // Super+W
		}
		time.Sleep(1200 * time.Millisecond)
	}

	// Verify live frame capture over QUIC.
	frame, err := cl.Frame(ctx)
	if err != nil || len(frame) == 0 {
		fmt.Printf("qlink demo: frame check failed: %v (len=%d)\n", err, len(frame))
	} else {
		_ = os.WriteFile("bin/qlink-demo.jpg", frame, 0644)
		doneMsg := fmt.Sprintf("qlink demo COMPLETE: 10 visible cmds, 5 WM ops, live frame %d B", len(frame))
		fmt.Println(doneMsg)
		caps.push(doneMsg)
	}
}

const viewerHTML = `<!doctype html>
<html><head><meta charset="utf-8"><title>godeep qlink</title>
<style>
* { box-sizing: border-box; margin: 0; padding: 0; }
body { background: #000; overflow: hidden; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
#wrap { position: relative; width: 100vw; height: 100vh; display: flex; align-items: center; justify-content: center; }
#video { max-width: 100%; max-height: 100%; object-fit: contain; }
#captions {
  position: fixed; left: 50%; bottom: 24px; transform: translateX(-50%);
  width: min(92vw, 960px);
  background: rgba(16, 17, 26, 0.78);
  border: 1px solid rgba(122, 162, 247, 0.55);
  border-radius: 10px;
  padding: 10px 16px;
  color: #e0e6ff;
  font-size: 14px; line-height: 1.45;
  backdrop-filter: blur(6px);
  pointer-events: none;
}
.cap-line { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.cap-line:last-child { color: #7dcfff; font-weight: 600; }
</style></head><body>
<div id="wrap">
  <img id="video" src="/live.mjpeg" alt="Connecting to godeep qlink stream...">
  <div id="captions"><div class="cap-line">Connecting to godeep over QUIC...</div></div>
</div>
<script>
async function poll() {
  try {
    const lines = await fetch('/captions').then(r => r.json());
    if (lines && lines.length) {
      document.getElementById('captions').innerHTML =
        lines.map(l => '<div class="cap-line">' + l.replace(/</g,'&lt;') + '</div>').join('');
    }
  } catch (e) {}
}
setInterval(poll, 400);
poll();
</script></body></html>`
