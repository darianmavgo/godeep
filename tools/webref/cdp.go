package webref

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// ChromeCapture holds the live DOM box tree, network trace, and viewport
// screenshot captured from a real local Chrome/Chromium instance via CDP.
type ChromeCapture struct {
	URL      string      `json:"url"`
	Width    int         `json:"width"`
	Height   int         `json:"height"`
	DarkMode bool        `json:"dark_mode"`
	Boxes    *DOMBox     `json:"boxes,omitempty"`
	Net      NetTrace    `json:"net"`
	Image    image.Image `json:"-"`
}

type cdpMessage struct {
	ID     int             `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *cdpError       `json:"error,omitempty"`
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type cdpClient struct {
	conn *websocket.Conn

	mu       sync.Mutex
	nextID   int
	pending  map[int]chan cdpMessage
	events   chan cdpMessage
	readErr  error
	readDone chan struct{}
}

func newCDPClient(ctx context.Context, wsURL string) (*cdpClient, error) {
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(64 << 20) // 64 MiB for large screenshots/DOM trees
	c := &cdpClient{
		conn:     conn,
		pending:  make(map[int]chan cdpMessage),
		events:   make(chan cdpMessage, 512),
		readDone: make(chan struct{}),
	}
	go c.readLoop()
	return c, nil
}

func (c *cdpClient) readLoop() {
	defer close(c.readDone)
	for {
		_, data, err := c.conn.Read(context.Background())
		if err != nil {
			c.mu.Lock()
			c.readErr = err
			for id, ch := range c.pending {
				close(ch)
				delete(c.pending, id)
			}
			c.mu.Unlock()
			return
		}
		var msg cdpMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		if msg.ID != 0 {
			c.mu.Lock()
			ch, ok := c.pending[msg.ID]
			if ok {
				delete(c.pending, msg.ID)
			}
			c.mu.Unlock()
			if ok {
				ch <- msg
			}
			continue
		}
		if msg.Method != "" {
			select {
			case c.events <- msg:
			default:
			}
		}
	}
}

func (c *cdpClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan cdpMessage, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	req := map[string]any{"id": id, "method": method}
	if params != nil {
		req["params"] = params
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if err := c.conn.Write(ctx, websocket.MessageText, raw); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}

	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	case msg, ok := <-ch:
		if !ok {
			c.mu.Lock()
			rerr := c.readErr
			c.mu.Unlock()
			if rerr == nil {
				rerr = io.EOF
			}
			return nil, fmt.Errorf("cdp %s: connection closed: %w", method, rerr)
		}
		if msg.Error != nil {
			return nil, fmt.Errorf("cdp %s: %s (code %d)", method, msg.Error.Message, msg.Error.Code)
		}
		return msg.Result, nil
	}
}

func (c *cdpClient) close() {
	_ = c.conn.Close(websocket.StatusNormalClosure, "")
}

// chromeSession is a running Chrome with a CDP connection to its page.
type chromeSession struct {
	cmd         *exec.Cmd
	cdp         *cdpClient
	userDataDir string
	browserWS   string
}

// startChrome launches Chrome with an isolated temporary profile and remote
// debugging, and connects to its first page target. headful shows a window
// instead of --headless=new.
func startChrome(ctx context.Context, chromePath string, width, height int, headful bool, extraArgs ...string) (*chromeSession, error) {
	userDataDir, err := os.MkdirTemp("", "webref-cdp-*")
	if err != nil {
		return nil, fmt.Errorf("webref: create temp chrome profile: %w", err)
	}
	args := []string{
		"--remote-debugging-port=0",
		"--remote-debugging-address=127.0.0.1",
		"--user-data-dir=" + userDataDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-dev-shm-usage",
		fmt.Sprintf("--window-size=%d,%d", width, height),
	}
	if !headful {
		args = append(args, "--headless=new", "--mute-audio", "--disable-gpu", "--hide-scrollbars", "--disable-lcd-text")
	}
	args = append(args, extraArgs...)
	args = append(args, "about:blank")

	cmd := exec.CommandContext(ctx, chromePath, args...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		os.RemoveAll(userDataDir)
		return nil, fmt.Errorf("webref: chrome stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		os.RemoveAll(userDataDir)
		return nil, fmt.Errorf("webref: start chrome: %w", err)
	}
	s := &chromeSession{cmd: cmd, userDataDir: userDataDir}
	wsBrowserURL, err := waitForDevToolsURL(ctx, stderr)
	if err != nil {
		s.close()
		return nil, err
	}
	s.browserWS = wsBrowserURL
	pageWSURL, err := discoverPageTarget(ctx, wsBrowserURL)
	if err != nil {
		s.close()
		return nil, err
	}
	s.cdp, err = newCDPClient(ctx, pageWSURL)
	if err != nil {
		s.close()
		return nil, fmt.Errorf("webref: dial cdp: %w", err)
	}
	return s, nil
}

func (s *chromeSession) close() {
	if s.cdp != nil {
		s.cdp.close()
	}
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
		_ = s.cmd.Wait()
	}
	// Chrome's child processes may hold the profile for a moment.
	for i := 0; i < 10; i++ {
		if os.RemoveAll(s.userDataDir) == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// CaptureChrome launches a real local Headless Chrome instance with an isolated
// profile, navigates to targetURL, and captures its DOM box tree, network hops,
// and viewport PNG screenshot over Chrome DevTools Protocol (CDP).
func CaptureChrome(ctx context.Context, chromePath, targetURL string, width, height int, settle time.Duration) (*ChromeCapture, error) {
	if targetURL == "" {
		return nil, errors.New("webref: targetURL must not be empty")
	}
	if chromePath == "" {
		var err error
		chromePath, err = FindChrome()
		if err != nil {
			return nil, err
		}
	}
	if width <= 0 {
		width = defaultViewportWidth
	}
	if height <= 0 {
		height = defaultViewportHeight
	}
	if settle <= 0 {
		settle = 800 * time.Millisecond
	}

	sess, err := startChrome(ctx, chromePath, width, height, false,
		"--disable-lcd-text", "--font-render-hinting=none") // Gomium smooths letters in gray and keeps their shapes
	if err != nil {
		return nil, err
	}
	defer sess.close()
	cdp := sess.cdp

	for _, enable := range []string{"Page.enable", "Network.enable", "Runtime.enable"} {
		if _, err := cdp.call(ctx, enable, nil); err != nil {
			return nil, err
		}
	}
	if _, err := cdp.call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             width,
		"height":            height,
		"deviceScaleFactor": 1,
		"mobile":            false,
	}); err != nil {
		return nil, err
	}

	if _, err := cdp.call(ctx, "Page.navigate", map[string]any{"url": targetURL}); err != nil {
		return nil, err
	}

	// Collect network events until loadEventFired + settle window.
	reqIndex := make(map[string]int)
	var hops []NetHop
	recordEvent := func(ev cdpMessage) {
		switch ev.Method {
		case "Network.requestWillBeSent":
			var p struct {
				RequestID string `json:"requestId"`
				Request   struct {
					URL     string            `json:"url"`
					Method  string            `json:"method"`
					Headers map[string]string `json:"headers"`
				} `json:"request"`
			}
			if json.Unmarshal(ev.Params, &p) != nil || p.Request.URL == "" {
				return
			}
			if strings.HasPrefix(p.Request.URL, "data:") || strings.HasPrefix(p.Request.URL, "about:") {
				return
			}
			hop := NetHop{
				Method: p.Request.Method,
				URL:    p.Request.URL,
			}
			for k, v := range p.Request.Headers {
				lk := strings.ToLower(k)
				switch {
				case lk == "content-type":
					hop.ContentType = v
				case lk == "origin":
					hop.Origin = v
				case lk == "referer":
					hop.Referer = v
				case strings.HasPrefix(lk, "sec-fetch-"):
					if hop.SecFetch == nil {
						hop.SecFetch = make(map[string]string)
					}
					hop.SecFetch[strings.TrimPrefix(lk, "sec-fetch-")] = v
				}
			}
			reqIndex[p.RequestID] = len(hops)
			hops = append(hops, hop)
		case "Network.responseReceived":
			var p struct {
				RequestID string `json:"requestId"`
				Response  struct {
					URL     string            `json:"url"`
					Status  int               `json:"status"`
					Headers map[string]string `json:"headers"`
				} `json:"response"`
			}
			if json.Unmarshal(ev.Params, &p) != nil {
				return
			}
			idx, ok := reqIndex[p.RequestID]
			if !ok {
				return
			}
			hops[idx].Status = p.Response.Status
			if p.Response.URL != "" {
				hops[idx].URL = p.Response.URL
			}
			for k, v := range p.Response.Headers {
				if strings.EqualFold(k, "location") {
					hops[idx].Location = v
				}
			}
		}
	}

	loadTimer := time.NewTimer(15 * time.Second)
	defer loadTimer.Stop()
	loaded := false
	for !loaded {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-loadTimer.C:
			loaded = true
		case ev := <-cdp.events:
			recordEvent(ev)
			if ev.Method == "Page.loadEventFired" {
				loaded = true
			}
		}
	}

	settleTimer := time.NewTimer(settle)
	defer settleTimer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-settleTimer.C:
			goto settled
		case ev := <-cdp.events:
			recordEvent(ev)
		}
	}

settled:
	boxes, err := extractChromeDOMBoxes(ctx, cdp)
	if err != nil {
		return nil, err
	}
	darkMode := detectChromeDarkMode(ctx, cdp)

	shotRaw, err := cdp.call(ctx, "Page.captureScreenshot", map[string]any{"format": "png"})
	if err != nil {
		return nil, err
	}
	var shotRes struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(shotRaw, &shotRes); err != nil {
		return nil, fmt.Errorf("webref: decode screenshot response: %w", err)
	}
	pngBytes, err := base64.StdEncoding.DecodeString(shotRes.Data)
	if err != nil {
		return nil, fmt.Errorf("webref: decode screenshot base64: %w", err)
	}
	img, err := png.Decode(strings.NewReader(string(pngBytes)))
	if err != nil {
		return nil, fmt.Errorf("webref: decode chrome png: %w", err)
	}

	return &ChromeCapture{
		URL:      targetURL,
		Width:    width,
		Height:   height,
		DarkMode: darkMode,
		Boxes:    boxes,
		Net:      NetTrace{Name: "chrome", Hops: hops},
		Image:    img,
	}, nil
}

func waitForDevToolsURL(ctx context.Context, stderr io.Reader) (string, error) {
	ch := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			line := sc.Text()
			if idx := strings.Index(line, "DevTools listening on "); idx >= 0 {
				ch <- strings.TrimSpace(line[idx+len("DevTools listening on "):])
				// Drain remaining stderr so Chrome never blocks on pipe writes.
				_, _ = io.Copy(io.Discard, stderr)
				return
			}
		}
		if err := sc.Err(); err != nil {
			errCh <- err
		} else {
			errCh <- errors.New("webref: chrome exited before printing DevTools URL")
		}
	}()

	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case err := <-errCh:
		return "", err
	case wsURL := <-ch:
		return wsURL, nil
	case <-time.After(15 * time.Second):
		return "", errors.New("webref: timed out waiting for Chrome DevTools")
	}
}

func discoverPageTarget(ctx context.Context, browserWSURL string) (string, error) {
	u, err := url.Parse(browserWSURL)
	if err != nil {
		return "", fmt.Errorf("webref: parse browser ws url %q: %w", browserWSURL, err)
	}
	listURL := "http://" + u.Host + "/json/list"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("webref: fetch %s: %w", listURL, err)
	}
	defer resp.Body.Close()

	var targets []struct {
		Type                 string `json:"type"`
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return "", fmt.Errorf("webref: decode target list: %w", err)
	}
	for _, t := range targets {
		if t.Type == "page" && t.WebSocketDebuggerURL != "" {
			return t.WebSocketDebuggerURL, nil
		}
	}
	return "", errors.New("webref: no page target in Chrome DevTools list")
}

const chromeBoxExtractJS = `(() => {
  function seg(el) {
    let s = el.tagName.toLowerCase();
    if (el.id) s += '#' + el.id;
    const cls = (typeof el.className === 'string' ? el.className : '').trim();
    if (cls) {
      const parts = cls.split(/\s+/).filter(Boolean);
      if (parts.length) s += '.' + parts.join('.');
    }
    return s;
  }
  function walk(el, parentPath) {
    const p = parentPath ? parentPath + ' > ' + seg(el) : seg(el);
    const r = el.getBoundingClientRect();
    const cs = window.getComputedStyle(el);
    const node = {
      path: p,
      rect: { x: r.left + window.scrollX, y: r.top + window.scrollY, w: r.width, h: r.height },
      computed_style: {
        display: cs.display || '',
        position: cs.position || '',
        color: cs.color || '',
        'background-color': cs.backgroundColor || '',
        'font-size': cs.fontSize || ''
      },
      children: []
    };
    for (const child of el.children) {
      const tag = child.tagName.toLowerCase();
      if (tag === 'head' || tag === 'script' || tag === 'style' || tag === 'meta' || tag === 'link' || tag === 'title') continue;
      node.children.push(walk(child, p));
    }
    return node;
  }
  if (!document.documentElement) return null;
  return walk(document.documentElement, '');
})()`

func extractChromeDOMBoxes(ctx context.Context, cdp *cdpClient) (*DOMBox, error) {
	raw, err := cdp.call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    chromeBoxExtractJS,
		"returnByValue": true,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Result struct {
			Value *DOMBox `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("webref: decode DOM boxes from Chrome: %w", err)
	}
	return res.Result.Value, nil
}

func detectChromeDarkMode(ctx context.Context, cdp *cdpClient) bool {
	raw, err := cdp.call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    `Boolean(window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches)`,
		"returnByValue": true,
	})
	if err != nil {
		return false
	}
	var res struct {
		Result struct {
			Value bool `json:"value"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &res) != nil {
		return false
	}
	return res.Result.Value
}
