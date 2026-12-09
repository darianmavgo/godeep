//go:build !godeep

package gooutside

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
)

const cliUsage = "usage: godeep-hosted gooutside HOST:PORT|usb <exec CMD... | logs | shot OUT.jpg | view | demo | put LOCAL VOLUME:PATH | push IMAGE [-reboot]>\n"

// CLI is the host client for a running godeep. args are the words after
// `godeep-hosted gooutside`. It returns a process exit code.
func CLI(args []string) int {
	if len(args) < 2 {
		fmt.Fprint(os.Stderr, cliUsage)
		return 2
	}
	addr := args[0]
	sub := args[1]
	if addr == "usb" {
		addr = USBAddr
	} else {
		host, port := addr, fmt.Sprintf("%d", DefaultPort)
		if h, p, err := net.SplitHostPort(addr); err == nil {
			host, port = h, p
		}
		if net.ParseIP(host) == nil {
			if tp, ok := newTailscaleTracker(false, nil).ResolvePeer(host); ok && tp.IP != "" {
				host = tp.IP
			}
		}
		addr = net.JoinHostPort(host, port)
	}

	pc, err := net.ListenPacket("udp", ":0")
	if err != nil {
		fmt.Fprintf(os.Stderr, "gooutside: listen udp: %v\n", err)
		return 1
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

	var cfg ClientConfig
	if keyPath := os.Getenv("GOOUTSIDE_KEY"); keyPath != "" {
		pemBytes, err := os.ReadFile(keyPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gooutside: read GOOUTSIDE_KEY %s: %v\n", keyPath, err)
			return 1
		}
		priv, err := ParseSSHPrivateKey(pemBytes)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gooutside: parse GOOUTSIDE_KEY: %v\n", err)
			return 1
		}
		cfg.ClientKey = priv
	}

	cl, err := DialWithConfig(ctx, pc, addr, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gooutside: dial %s: %v\n", addr, err)
		return 1
	}
	defer cl.Close()

	switch sub {
	case "exec":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: godeep-hosted gooutside HOST:PORT exec CMD...")
			return 2
		}
		out, err := cl.Exec(ctx, strings.Join(args[2:], " "))
		if err != nil {
			fmt.Fprintf(os.Stderr, "gooutside: exec: %v\n", err)
			return 1
		}
		_, _ = os.Stdout.Write(out)
	case "logs":
		out, err := cl.Logs(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gooutside: logs: %v\n", err)
			return 1
		}
		_, _ = os.Stdout.Write(out)
	case "shot":
		outPath := "bin/gooutside-shot.jpg"
		if len(args) >= 3 {
			outPath = args[2]
		}
		frame, err := cl.Frame(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gooutside: frame: %v\n", err)
			return 1
		}
		if len(frame) == 0 {
			fmt.Fprintln(os.Stderr, "gooutside: empty frame")
			return 1
		}
		if err := os.WriteFile(outPath, frame, 0644); err != nil {
			fmt.Fprintf(os.Stderr, "gooutside: write %s: %v\n", outPath, err)
			return 1
		}
		fmt.Printf("gooutside: saved %s (%d bytes)\n", outPath, len(frame))
	case "put":
		if len(args) != 4 {
			fmt.Fprintln(os.Stderr, "usage: godeep-hosted gooutside HOST:PORT put LOCAL VOLUME:PATH")
			return 2
		}
		data, err := os.ReadFile(args[2])
		if err == nil {
			err = cl.Put(ctx, args[3], bytes.NewReader(data), int64(len(data)))
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "gooutside: put: %v\n", err)
			return 1
		}
		fmt.Printf("gooutside: %s -> %s (%d bytes)\n", args[2], args[3], len(data))
	case "push":
		if err := pushSlot(ctx, cl, args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "gooutside: push: %v\n", err)
			return 1
		}
	case "view":
		runViewer(ctx, cl, nil)
	case "demo":
		runDemo(ctx, cl)
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q (want exec, logs, shot, view, demo, put, push)\n", sub)
		return 2
	}
	return 0
}

// pushSlot puts a kernel Image (or Image.gz) in the latest slot and, with
// -reboot, reboots into it.
func pushSlot(ctx context.Context, cl *Client, args []string) error {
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
	fmt.Printf("gooutside: %s -> %s: %d KB in %.1fs (%.1f MB/s)\n", file, SlotImage, res.Gzipped/1024, res.Took.Seconds(), float64(res.Gzipped)/res.Took.Seconds()/1e6)
	if !reboot {
		fmt.Println("gooutside: the next boot of the latest slot runs it (godeep-hosted gooutside usb exec reboot)")
		return nil
	}
	fmt.Println("gooutside: rebooting godeep")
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

func runViewer(ctx context.Context, cl *Client, caps *captionState) {
	if caps == nil {
		caps = &captionState{}
	}
	// The viewer is a host process, so this poller is not a godeep Proc.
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
	fmt.Printf("GoOutside viewer: http://%s (live QUIC video + 3-line captions)\n", addr)
	openBrowser("http://" + addr)
	_ = http.ListenAndServe(addr, mux)
}

func runDemo(ctx context.Context, cl *Client) {
	caps := &captionState{}
	go runViewer(ctx, cl, caps)
	time.Sleep(1 * time.Second)

	cmds := []string{
		"ps",
		"ls /",
		"mkdir /ram/qdemo",
		"echo hello-from-gooutside > /ram/qdemo/a.txt",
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

	frame, err := cl.Frame(ctx)
	if err != nil || len(frame) == 0 {
		fmt.Printf("gooutside demo: frame check failed: %v (len=%d)\n", err, len(frame))
	} else {
		_ = os.WriteFile("bin/gooutside-demo.jpg", frame, 0644)
		doneMsg := fmt.Sprintf("gooutside demo COMPLETE: 10 visible cmds, 5 WM ops, live frame %d B", len(frame))
		fmt.Println(doneMsg)
		caps.push(doneMsg)
	}
}

const viewerHTML = `<!doctype html>
<html><head><meta charset="utf-8"><title>godeep GoOutside</title>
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
  <img id="video" src="/live.mjpeg" alt="Connecting to godeep GoOutside stream...">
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
