package webref

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Tabs is a headless Chromium without sound, with a new profile of its own that
// goes when it stops, whose tabs are driven through its DevTools protocol. It
// reaches this computer alone.
type Tabs struct {
	cmd     *exec.Cmd
	conn    *websocket.Conn
	profile string

	mu    sync.Mutex
	last  int
	waits map[int]chan cdpMessage
}

// Tab is one of them. It shares cookies and storage with no other.
type Tab struct {
	t                *Tabs
	browser, session string
}

// StartTabs starts program with windows of width and height.
func StartTabs(program string, width, height int) (*Tabs, error) {
	dir, err := os.MkdirTemp("", "webref-tabs-*")
	if err != nil {
		return nil, err
	}
	t := &Tabs{waits: map[int]chan cdpMessage{}, profile: dir}
	t.cmd = exec.Command(program, "--headless=new", "--mute-audio", "--remote-debugging-port=0", "--user-data-dir="+dir, "--no-first-run",
		"--no-default-browser-check", "--hide-scrollbars", "--force-device-scale-factor=1", "--force-color-profile=srgb",
		"--disable-background-networking", "--disable-component-update", "--disable-sync", "--disable-background-timer-throttling",
		"--disable-backgrounding-occluded-windows", "--disable-renderer-backgrounding", fmt.Sprintf("--window-size=%d,%d", width, height),
		"--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE localhost , EXCLUDE 127.0.0.1", "about:blank")
	if err := t.cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	var port []byte
	for wait := 50 * time.Millisecond; ; wait *= 2 {
		time.Sleep(wait)
		if port, _ = os.ReadFile(filepath.Join(dir, "DevToolsActivePort")); len(strings.Fields(string(port))) == 2 {
			break
		}
		if wait > 10*time.Second {
			t.Close()
			return nil, errors.New("webref: Chromium doesn't answer")
		}
	}
	lines := strings.Fields(string(port))
	t.conn, _, err = websocket.Dial(context.Background(), "ws://127.0.0.1:"+lines[0]+lines[1], nil)
	if err != nil {
		t.Close()
		return nil, err
	}
	t.conn.SetReadLimit(256 << 20)
	go t.read()
	return t, nil
}

// Close ends the browser and deletes its profile.
func (t *Tabs) Close() {
	if t.conn != nil {
		_ = t.call("", "Browser.close", map[string]any{}, nil)
	}
	ended := make(chan struct{})
	go func() { _ = t.cmd.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		_ = t.cmd.Process.Kill()
		<-ended
	}
	for range 10 { // its children hold the profile for a moment
		if os.RemoveAll(t.profile) == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (t *Tabs) read() {
	for {
		_, b, err := t.conn.Read(context.Background())
		if err != nil {
			return
		}
		var m cdpMessage
		if json.Unmarshal(b, &m) != nil || m.ID == 0 {
			continue
		}
		t.mu.Lock()
		ch := t.waits[m.ID]
		delete(t.waits, m.ID)
		t.mu.Unlock()
		if ch != nil {
			ch <- m
		}
	}
}

func (t *Tabs) call(session, method string, params, out any) error {
	t.mu.Lock()
	t.last++
	id, ch := t.last, make(chan cdpMessage, 1)
	t.waits[id] = ch
	t.mu.Unlock()
	msg := map[string]any{"id": id, "method": method, "params": params}
	if session != "" {
		msg["sessionId"] = session
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if err := t.conn.Write(context.Background(), websocket.MessageText, b); err != nil {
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
	case <-time.After(20 * time.Second):
		return errors.New(method + ": no answer")
	}
}

// Open shows address in a new tab.
func (t *Tabs) Open(address string, width, height int) (*Tab, error) {
	tab := &Tab{t: t}
	var in struct {
		ID string `json:"browserContextId"`
	}
	if err := t.call("", "Target.createBrowserContext", map[string]any{}, &in); err != nil {
		return nil, err
	}
	tab.browser = in.ID
	var target struct {
		ID string `json:"targetId"`
	}
	if err := t.call("", "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": in.ID, "width": width, "height": height, "newWindow": true}, &target); err != nil {
		tab.Close()
		return nil, err
	}
	var at struct {
		ID string `json:"sessionId"`
	}
	if err := t.call("", "Target.attachToTarget", map[string]any{"targetId": target.ID, "flatten": true}, &at); err != nil {
		tab.Close()
		return nil, err
	}
	tab.session = at.ID
	_ = t.call(at.ID, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, nil)
	_ = t.call(at.ID, "Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": height, "deviceScaleFactor": 1, "mobile": false}, nil)
	// Without this, a page that asks for a passkey opens a window of Windows.
	if err := t.call(at.ID, "WebAuthn.enable", map[string]any{"enableUI": false}, nil); err != nil {
		tab.Close()
		return nil, err
	}
	return tab, t.call(at.ID, "Page.navigate", map[string]any{"url": address}, nil)
}

// Eval is the value of src in the tab's page if it is text, or "".
func (tab *Tab) Eval(src string) string {
	var v struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
	}
	if tab.t.call(tab.session, "Runtime.evaluate", map[string]any{"expression": src, "returnByValue": true}, &v) != nil {
		return ""
	}
	s, _ := v.Result.Value.(string)
	return s
}

// Close closes the tab, and forgets what its pages stored.
func (tab *Tab) Close() {
	_ = tab.t.call("", "Target.disposeBrowserContext", map[string]any{"browserContextId": tab.browser}, nil)
}
