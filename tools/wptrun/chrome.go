package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// chrome is a headless Chrome with a profile of its own, driven through its
// DevTools protocol.
type chrome struct {
	cmd  *exec.Cmd
	conn *websocket.Conn

	mu    sync.Mutex
	last  int
	waits map[int]chan reply
}

type reply struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func startChrome(program, profile string) (*chrome, error) {
	_ = os.Remove(filepath.Join(profile, "DevToolsActivePort"))
	c := &chrome{waits: map[int]chan reply{}}
	c.cmd = exec.Command(program, "--headless=new", "--remote-debugging-port=0", "--user-data-dir="+profile, "--no-first-run",
		"--no-default-browser-check", "--ignore-certificate-errors", "--disable-popup-blocking", "--autoplay-policy=no-user-gesture-required",
		"--mute-audio", "--hide-scrollbars", "--force-device-scale-factor=1", "--force-color-profile=srgb", "--disable-background-networking", "--disable-component-update", "--disable-sync",
		"--disable-background-timer-throttling", "--disable-backgrounding-occluded-windows", "--disable-renderer-backgrounding",
		fmt.Sprintf("--window-size=%d,%d", viewW, viewH),
		"--host-resolver-rules=MAP nonexistent.* ~NOTFOUND, MAP *.web-platform.test 127.0.0.1, MAP web-platform.test 127.0.0.1, MAP *.not-web-platform.test 127.0.0.1, MAP not-web-platform.test 127.0.0.1", "about:blank")
	if err := c.cmd.Start(); err != nil {
		return nil, err
	}
	var port []byte
	for wait := 100 * time.Millisecond; ; wait *= 2 {
		time.Sleep(wait)
		if port, _ = os.ReadFile(filepath.Join(profile, "DevToolsActivePort")); len(port) > 0 {
			break
		}
		if wait > 5*time.Second {
			c.stop()
			return nil, errors.New("Chrome doesn't answer")
		}
	}
	lines := strings.Fields(string(port))
	conn, _, err := websocket.Dial(context.Background(), "ws://127.0.0.1:"+lines[0]+lines[1], nil)
	if err != nil {
		c.stop()
		return nil, err
	}
	conn.SetReadLimit(256 << 20)
	c.conn = conn
	go c.read()
	return c, nil
}

func (c *chrome) stop() { _ = c.cmd.Process.Kill(); _ = c.cmd.Wait() }

func (c *chrome) read() {
	for {
		_, b, err := c.conn.Read(context.Background())
		if err != nil {
			return
		}
		var m struct {
			ID int `json:"id"`
			reply
		}
		if json.Unmarshal(b, &m) != nil || m.ID == 0 {
			continue
		}
		c.mu.Lock()
		ch := c.waits[m.ID]
		delete(c.waits, m.ID)
		c.mu.Unlock()
		if ch != nil {
			ch <- m.reply
		}
	}
}

func (c *chrome) call(session, method string, params, out any) error {
	c.mu.Lock()
	c.last++
	id, ch := c.last, make(chan reply, 1)
	c.waits[id] = ch
	c.mu.Unlock()
	msg := map[string]any{"id": id, "method": method, "params": params}
	if session != "" {
		msg["sessionId"] = session
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if err := c.conn.Write(context.Background(), websocket.MessageText, b); err != nil {
		return err
	}
	select {
	case r := <-ch:
		if r.Error != nil {
			return errors.New(method + ": " + r.Error.Message)
		}
		if out != nil {
			return json.Unmarshal(r.Result, out)
		}
		return nil
	case <-time.After(15 * time.Second):
		return errors.New(method + ": no answer")
	}
}

type args = map[string]any

// open shows address in a window that shares nothing with others.
func (c *chrome) open(address string) (session string, done func(), err error) {
	var in struct {
		BrowserContextID string `json:"browserContextId"`
	}
	if err = c.call("", "Target.createBrowserContext", args{}, &in); err != nil {
		return "", nil, err
	}
	done = func() { _ = c.call("", "Target.disposeBrowserContext", in, nil) }
	var target struct {
		TargetID string `json:"targetId"`
	}
	if err = c.call("", "Target.createTarget", args{"url": "about:blank", "browserContextId": in.BrowserContextID, "width": viewW, "height": viewH, "newWindow": true}, &target); err != nil {
		return "", done, err
	}
	var at struct {
		SessionID string `json:"sessionId"`
	}
	if err = c.call("", "Target.attachToTarget", args{"targetId": target.TargetID, "flatten": true}, &at); err != nil {
		return "", done, err
	}
	_ = c.call(at.SessionID, "Emulation.setFocusEmulationEnabled", args{"enabled": true}, nil)
	_ = c.call(at.SessionID, "Emulation.setDeviceMetricsOverride", args{"width": viewW, "height": viewH, "deviceScaleFactor": 1, "mobile": false}, nil)
	// Passkeys are the page's own and none of this computer's: without this,
	// a page that asks for one opens a window of Windows.
	if err = c.call(at.SessionID, "WebAuthn.enable", args{"enableUI": false}, nil); err != nil {
		return "", done, err
	}
	return at.SessionID, done, c.call(at.SessionID, "Page.navigate", args{"url": address}, nil)
}

func (c *chrome) eval(session, src string) string {
	var v struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
	}
	if c.call(session, "Runtime.evaluate", args{"expression": src, "returnByValue": true}, &v) != nil {
		return ""
	}
	s, _ := v.Result.Value.(string)
	return s
}

func (c *chrome) run(t test) (r result) {
	r = result{URL: t.URL, Status: -1}
	begun := time.Now()
	defer func() { r.MS = time.Since(begun).Milliseconds() }()
	if t.Ref != "" {
		got, err := c.picture(t.address(), t.limit())
		if err != nil {
			r.Message = err.Error()
			return r
		}
		want, err := c.picture(address(t.Ref), t.limit())
		if err != nil {
			r.Message = "reference: " + err.Error()
			return r
		}
		return t.judge(r, got, want)
	}
	s, done, err := c.open(t.address())
	if done != nil {
		defer done()
	}
	if err != nil {
		r.Message = err.Error()
		return r
	}
	for end := begun.Add(t.limit()); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if s := c.eval(s, `typeof __wptrun === "string" ? __wptrun : ""`); s != "" {
			if json.Unmarshal([]byte(s), &r); r.Status >= 0 {
				return r
			}
		}
	}
	if len(r.Tests) == 0 {
		r.Message = "nothing was reported"
	}
	return r
}

func (c *chrome) picture(address string, limit time.Duration) (*image.NRGBA, error) {
	s, done, err := c.open(address)
	if done != nil {
		defer done()
	}
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if c.eval(s, `document.readyState === "complete" && location.href !== "about:blank" && !document.documentElement.classList.contains("reftest-wait") ? "yes" : ""`) == "" {
			continue
		}
		_ = c.call(s, "Runtime.evaluate", args{"expression": `document.fonts.ready.then(() => new Promise(f => requestAnimationFrame(() => requestAnimationFrame(f))))`, "awaitPromise": true}, nil)
		var shot struct {
			Data string `json:"data"`
		}
		if err := c.call(s, "Page.captureScreenshot", args{"format": "png"}, &shot); err != nil {
			return nil, err
		}
		b, err := base64.StdEncoding.DecodeString(shot.Data)
		if err != nil {
			return nil, err
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		out := image.NewNRGBA(image.Rect(0, 0, viewW, viewH))
		draw.Draw(out, out.Rect, img, img.Bounds().Min, draw.Src)
		return out, nil
	}
	return nil, fmt.Errorf("not ready after %v", limit)
}

func chromeAll(c *chrome, tests []test, n int, done func(result)) {
	queue := make(chan test)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			for t := range queue {
				done(c.run(t))
			}
		})
	}
	for _, t := range tests {
		queue <- t
	}
	close(queue)
	wg.Wait()
}
