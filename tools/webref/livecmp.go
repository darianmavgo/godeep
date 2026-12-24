package webref

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"godeep/pkg/settings"
)

// IDBStoreDump is one IndexedDB object store extracted from Chromium.
type IDBStoreDump struct {
	Origin    string `json:"origin"`
	DBName    string `json:"db_name"`
	StoreName string `json:"store_name"`
	KeyPath   string `json:"key_path"`
	Version   int64  `json:"version"`
}

// IDBRecordDump is one IndexedDB key/value record extracted from Chromium.
type IDBRecordDump struct {
	Origin    string `json:"origin"`
	DBName    string `json:"db_name"`
	StoreName string `json:"store_name"`
	Key       string `json:"key"`
	Value     string `json:"value"`
}

// HTTPCacheDump is one cacheable HTTP 200 response captured from Chromium
// to seed Gomium's godeep.db hash cache table.
type HTTPCacheDump struct {
	URL          string `json:"url"`
	ContentType  string `json:"content_type,omitempty"`
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"last_modified,omitempty"`
	Body         []byte `json:"-"`
	BodyBytes    int    `json:"body_bytes"`
}

// BrowserState holds the cookies, localStorage, IndexedDB, and HTTP cache
// extracted from a live Chromium session for a target URL.
type BrowserState struct {
	URL          string               `json:"url"`
	Origin       string               `json:"origin"`
	Cookies      []settings.WebCookie `json:"cookies,omitempty"`
	LocalStorage map[string]string    `json:"local_storage,omitempty"`
	IDBStores    []IDBStoreDump       `json:"idb_stores,omitempty"`
	IDBRecords   []IDBRecordDump      `json:"idb_records,omitempty"`
	CacheEntries []HTTPCacheDump      `json:"cache_entries,omitempty"`
}

// LiveChromeOptions configures CaptureChromeWithState.
type LiveChromeOptions struct {
	ChromePath   string
	ProfileDir   string
	Width        int
	Height       int
	Settle       time.Duration
	CaptureCache bool
	MaxCacheBody int // per-entry cap in bytes (default 256 KiB)
	MaxCacheSum  int // total cache bytes cap (default 2 MiB)
}

// LiveChromeResult holds the Win11 Chromium screenshot, full network I/O
// waterfall, and extracted state.
type LiveChromeResult struct {
	Image   image.Image
	State   BrowserState
	Network []LiveNetEntry
}

// CaptureChromeWithState launches real local Chromium on the target URL,
// captures a viewport screenshot, and extracts cookies, localStorage,
// IndexedDB databases/stores/records, and cacheable HTTP responses via CDP.
func CaptureChromeWithState(ctx context.Context, targetURL string, opt LiveChromeOptions) (*LiveChromeResult, error) {
	if opt.Width <= 0 {
		opt.Width = 1280
	}
	if opt.Height <= 0 {
		opt.Height = 800
	}
	if opt.Settle <= 0 {
		opt.Settle = 3 * time.Second
	}
	if opt.MaxCacheBody <= 0 {
		opt.MaxCacheBody = 256 << 10
	}
	if opt.MaxCacheSum <= 0 {
		opt.MaxCacheSum = 2 << 20
	}
	chromePath := opt.ChromePath
	if chromePath == "" {
		var err error
		chromePath, err = FindChrome()
		if err != nil {
			return nil, err
		}
	}

	userDir := opt.ProfileDir
	cleanupDir := false
	if userDir == "" {
		var err error
		userDir, err = os.MkdirTemp("", "godeep-livecmp-*")
		if err != nil {
			return nil, err
		}
		cleanupDir = true
	}
	if cleanupDir {
		defer os.RemoveAll(userDir)
	}

	args := []string{
		"--headless=new",
		"--disable-gpu",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-networking",
		"--disable-sync",
		"--disable-extensions",
		"--mute-audio",
		"--remote-debugging-port=0",
		fmt.Sprintf("--user-data-dir=%s", userDir),
		fmt.Sprintf("--window-size=%d,%d", opt.Width, opt.Height),
		"about:blank",
	}
	cmd := exec.CommandContext(ctx, chromePath, args...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("livecmp: start chrome: %w", err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	browserWS, err := waitForDevToolsURL(ctx, stderr)
	if err != nil {
		return nil, err
	}
	pageWS, err := discoverPageTarget(ctx, browserWS)
	if err != nil {
		return nil, err
	}
	c, err := newCDPClient(ctx, pageWS)
	if err != nil {
		return nil, err
	}
	defer c.close()

	if _, err := c.call(ctx, "Page.enable", nil); err != nil {
		return nil, err
	}
	if _, err := c.call(ctx, "Network.enable", map[string]any{
		"maxResourceBufferSize": 4 << 20,
		"maxTotalBufferSize":    16 << 20,
	}); err != nil {
		return nil, err
	}
	if _, err := c.call(ctx, "Runtime.enable", nil); err != nil {
		return nil, err
	}
	if _, err := c.call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             opt.Width,
		"height":            opt.Height,
		"deviceScaleFactor": 1,
		"mobile":            false,
	}); err != nil {
		return nil, err
	}

	if _, err := c.call(ctx, "Page.navigate", map[string]any{"url": targetURL}); err != nil {
		return nil, err
	}

	type netResp struct {
		reqID        string
		url          string
		status       int
		contentType  string
		etag         string
		lastModified string
		cacheControl string
	}
	type liveReqTrack struct {
		entry   LiveNetEntry
		startTS float64
	}
	var resps []netResp
	netByID := make(map[string]*liveReqTrack)
	var netOrder []string
	loaded := false
	deadline := time.NewTimer(25 * time.Second)
	defer deadline.Stop()
	var settleTimer *time.Timer
	var settleC <-chan time.Time

loop:
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			break loop
		case <-settleC:
			break loop
		case ev := <-c.events:
			switch ev.Method {
			case "Page.loadEventFired":
				if !loaded {
					loaded = true
					settleTimer = time.NewTimer(opt.Settle)
					settleC = settleTimer.C
				}
			case "Network.requestWillBeSent":
				var p struct {
					RequestID string  `json:"requestId"`
					Type      string  `json:"type"`
					Timestamp float64 `json:"timestamp"`
					Request   struct {
						URL     string            `json:"url"`
						Method  string            `json:"method"`
						Headers map[string]string `json:"headers"`
					} `json:"request"`
				}
				if json.Unmarshal(ev.Params, &p) == nil && p.RequestID != "" {
					tr := &liveReqTrack{
						startTS: p.Timestamp,
						entry: LiveNetEntry{
							URL:    p.Request.URL,
							Method: p.Request.Method,
							Kind:   NormalizeNetKind(p.Type),
						},
					}
					for k, v := range p.Request.Headers {
						switch strings.ToLower(k) {
						case "referer":
							tr.entry.Referer = v
						case "origin":
							tr.entry.Origin = v
						}
					}
					if _, exists := netByID[p.RequestID]; !exists {
						netOrder = append(netOrder, p.RequestID)
					}
					netByID[p.RequestID] = tr
				}
			case "Network.responseReceived":
				var p struct {
					RequestID string  `json:"requestId"`
					Type      string  `json:"type"`
					Timestamp float64 `json:"timestamp"`
					Response  struct {
						URL               string            `json:"url"`
						Status            int               `json:"status"`
						Protocol          string            `json:"protocol"`
						MimeType          string            `json:"mimeType"`
						FromDiskCache     bool              `json:"fromDiskCache"`
						FromMemoryCache   bool              `json:"fromMemoryCache"`
						EncodedDataLength float64           `json:"encodedDataLength"`
						Headers           map[string]string `json:"headers"`
					} `json:"response"`
				}
				if json.Unmarshal(ev.Params, &p) == nil {
					if tr, ok := netByID[p.RequestID]; ok {
						tr.entry.URL = p.Response.URL
						tr.entry.Status = p.Response.Status
						tr.entry.Protocol = p.Response.Protocol
						tr.entry.MimeType = p.Response.MimeType
						tr.entry.FromCache = p.Response.FromDiskCache || p.Response.FromMemoryCache
						if p.Type != "" {
							tr.entry.Kind = NormalizeNetKind(p.Type)
						}
						if p.Response.EncodedDataLength > 0 {
							tr.entry.Bytes = int(p.Response.EncodedDataLength)
						}
						if tr.startTS > 0 && p.Timestamp >= tr.startTS {
							tr.entry.DurationMS = int64((p.Timestamp - tr.startTS) * 1000)
						}
					}
					if opt.CaptureCache && p.Response.Status == 200 &&
						(strings.HasPrefix(p.Response.URL, "http://") || strings.HasPrefix(p.Response.URL, "https://")) {
						nr := netResp{reqID: p.RequestID, url: p.Response.URL, status: p.Response.Status}
						for k, v := range p.Response.Headers {
							switch strings.ToLower(k) {
							case "content-type":
								nr.contentType = v
							case "etag":
								nr.etag = v
							case "last-modified":
								nr.lastModified = v
							case "cache-control":
								nr.cacheControl = strings.ToLower(v)
							}
						}
						if !strings.Contains(nr.cacheControl, "no-store") {
							resps = append(resps, nr)
						}
					}
				}
			case "Network.loadingFinished":
				var p struct {
					RequestID         string  `json:"requestId"`
					Timestamp         float64 `json:"timestamp"`
					EncodedDataLength float64 `json:"encodedDataLength"`
				}
				if json.Unmarshal(ev.Params, &p) == nil {
					if tr, ok := netByID[p.RequestID]; ok {
						if p.EncodedDataLength > 0 {
							tr.entry.Bytes = int(p.EncodedDataLength)
						}
						if tr.startTS > 0 && p.Timestamp >= tr.startTS {
							tr.entry.DurationMS = int64((p.Timestamp - tr.startTS) * 1000)
						}
					}
				}
			case "Network.loadingFailed":
				var p struct {
					RequestID string `json:"requestId"`
					ErrorText string `json:"errorText"`
				}
				if json.Unmarshal(ev.Params, &p) == nil {
					if tr, ok := netByID[p.RequestID]; ok {
						tr.entry.Error = p.ErrorText
					}
				}
			}
		}
	}
	if settleTimer != nil {
		settleTimer.Stop()
	}

	// Capture Chromium screenshot.
	shotRaw, err := c.call(ctx, "Page.captureScreenshot", map[string]any{"format": "png"})
	if err != nil {
		return nil, fmt.Errorf("livecmp: capture screenshot: %w", err)
	}
	var shotRes struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(shotRaw, &shotRes); err != nil {
		return nil, err
	}
	pngBytes, err := base64.StdEncoding.DecodeString(shotRes.Data)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, err
	}

	u, _ := url.Parse(targetURL)
	origin := ""
	if u != nil && u.Scheme != "" && u.Host != "" {
		origin = u.Scheme + "://" + u.Host
	}
	state := BrowserState{
		URL:          targetURL,
		Origin:       origin,
		LocalStorage: map[string]string{},
	}

	// 1. Cookies via CDP Network.getAllCookies.
	if rawCookies, err := c.call(ctx, "Network.getAllCookies", nil); err == nil {
		var parsed struct {
			Cookies []CDPCookie `json:"cookies"`
		}
		if json.Unmarshal(rawCookies, &parsed) == nil {
			var domains []string
			if u != nil && u.Hostname() != "" {
				host := strings.ToLower(u.Hostname())
				parts := strings.Split(host, ".")
				if len(parts) >= 2 {
					domains = append(domains, strings.Join(parts[len(parts)-2:], "."))
				} else {
					domains = append(domains, host)
				}
			}
			state.Cookies = ConvertCDPCookies(parsed.Cookies, domains, time.Now())
		}
	}

	// 2. localStorage + IndexedDB via async Runtime.evaluate.
	const dumpJS = `(async () => {
		const out = { origin: location.origin, ls: {}, stores: [], records: [] };
		try {
			for (let i = 0; i < localStorage.length; i++) {
				const k = localStorage.key(i);
				if (k !== null) out.ls[k] = String(localStorage.getItem(k) ?? "");
			}
		} catch (_) {}
		try {
			if (typeof indexedDB !== "undefined" && typeof indexedDB.databases === "function") {
				const dbs = await indexedDB.databases();
				for (const info of dbs) {
					if (!info || !info.name) continue;
					const db = await new Promise((resolve, reject) => {
						const req = indexedDB.open(info.name);
						req.onsuccess = () => resolve(req.result);
						req.onerror = () => reject(req.error);
					}).catch(() => null);
					if (!db) continue;
					const names = Array.from(db.objectStoreNames || []);
					for (const sn of names) {
						try {
							const tx = db.transaction(sn, "readonly");
							const st = tx.objectStore(sn);
							const kp = typeof st.keyPath === "string" ? st.keyPath : (Array.isArray(st.keyPath) ? st.keyPath.join(",") : "");
							out.stores.push({ origin: location.origin, db_name: db.name, store_name: sn, key_path: kp, version: db.version || 1 });
							await new Promise((resolve) => {
								let count = 0;
								const creq = st.openCursor();
								creq.onsuccess = () => {
									const cur = creq.result;
									if (!cur || count >= 200) { resolve(); return; }
									count++;
									try {
										const val = JSON.stringify(cur.value);
										if (val && val.length <= 65536) {
											out.records.push({
												origin: location.origin,
												db_name: db.name,
												store_name: sn,
												key: String(cur.key),
												value: val,
											});
										}
									} catch (_) {}
									cur.continue();
								};
								creq.onerror = () => resolve();
							});
						} catch (_) {}
					}
					db.close();
				}
			}
		} catch (_) {}
		return JSON.stringify(out);
	})()`

	if evalRaw, err := c.call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    dumpJS,
		"awaitPromise":  true,
		"returnByValue": true,
	}); err == nil {
		var evalRes struct {
			Result struct {
				Value string `json:"value"`
			} `json:"result"`
		}
		if json.Unmarshal(evalRaw, &evalRes) == nil && evalRes.Result.Value != "" {
			var dumped struct {
				Origin  string            `json:"origin"`
				LS      map[string]string `json:"ls"`
				Stores  []IDBStoreDump    `json:"stores"`
				Records []IDBRecordDump   `json:"records"`
			}
			if json.Unmarshal([]byte(evalRes.Result.Value), &dumped) == nil {
				if dumped.Origin != "" {
					state.Origin = dumped.Origin
				}
				state.LocalStorage = dumped.LS
				state.IDBStores = dumped.Stores
				state.IDBRecords = dumped.Records
			}
		}
	}

	// 3. Cacheable HTTP 200 responses via Network.getResponseBody.
	if opt.CaptureCache && len(resps) > 0 {
		seen := map[string]bool{}
		totalBytes := 0
		for _, nr := range resps {
			if seen[nr.url] || totalBytes >= opt.MaxCacheSum || len(state.CacheEntries) >= 32 {
				continue
			}
			seen[nr.url] = true
			bodyRaw, err := c.call(ctx, "Network.getResponseBody", map[string]any{"requestId": nr.reqID})
			if err != nil {
				continue
			}
			var br struct {
				Body          string `json:"body"`
				Base64Encoded bool   `json:"base64Encoded"`
			}
			if json.Unmarshal(bodyRaw, &br) != nil {
				continue
			}
			var body []byte
			if br.Base64Encoded {
				body, err = base64.StdEncoding.DecodeString(br.Body)
				if err != nil {
					continue
				}
			} else {
				body = []byte(br.Body)
			}
			if len(body) == 0 || len(body) > opt.MaxCacheBody || totalBytes+len(body) > opt.MaxCacheSum {
				continue
			}
			totalBytes += len(body)
			state.CacheEntries = append(state.CacheEntries, HTTPCacheDump{
				URL:          nr.url,
				ContentType:  nr.contentType,
				ETag:         nr.etag,
				LastModified: nr.lastModified,
				Body:         body,
				BodyBytes:    len(body),
			})
		}
	}

	netEntries := make([]LiveNetEntry, 0, len(netOrder))
	for _, id := range netOrder {
		if tr := netByID[id]; tr != nil {
			netEntries = append(netEntries, tr.entry)
		}
	}

	return &LiveChromeResult{Image: img, State: state, Network: netEntries}, nil
}

// FormatBrowserStateSQL formats a single SQL transaction that upserts cookies,
// localStorage, IndexedDB stores/records, and HTTP cache entries into godeep.db.
func FormatBrowserStateSQL(state BrowserState) string {
	var b strings.Builder

	// 1. Cookies
	for _, c := range state.Cookies {
		table, column, value := "web_cookies", "", ""
		if c.PartitionKey != "" {
			table, column, value = "web_cookies_partitioned", ", partition_key", ", "+sqlQuote(c.PartitionKey)
		}
		fmt.Fprintf(&b,
			"INSERT OR REPLACE INTO "+table+" (domain, path, name, value, host_only, secure, http_only, same_site, expires_ms, created_ms"+column+") VALUES (%s, %s, %s, %s, %d, %d, %d, %d, %d, %d"+strings.ReplaceAll(value, "%", "%%")+");\n",
			sqlQuote(c.Domain), sqlQuote(c.Path), sqlQuote(c.Name), sqlQuote(c.Value),
			boolToInt(c.HostOnly), boolToInt(c.Secure), boolToInt(c.HttpOnly),
			c.SameSite, c.ExpiresMS, c.CreatedMS,
		)
	}

	// 2. localStorage
	if state.Origin != "" {
		for k, v := range state.LocalStorage {
			fmt.Fprintf(&b,
				"INSERT OR REPLACE INTO web_local_storage (origin, key, value) VALUES (%s, %s, %s);\n",
				sqlQuote(state.Origin), sqlQuote(k), sqlQuote(v),
			)
		}
	}

	// 3. IndexedDB stores & records
	for _, s := range state.IDBStores {
		ver := s.Version
		if ver <= 0 {
			ver = 1
		}
		fmt.Fprintf(&b,
			"INSERT OR REPLACE INTO web_idb_stores (origin, db_name, store_name, key_path, version) VALUES (%s, %s, %s, %s, %d);\n",
			sqlQuote(s.Origin), sqlQuote(s.DBName), sqlQuote(s.StoreName), sqlQuote(s.KeyPath), ver,
		)
	}
	for _, r := range state.IDBRecords {
		fmt.Fprintf(&b,
			"INSERT OR REPLACE INTO web_idb_records (origin, db_name, store_name, key, value) VALUES (%s, %s, %s, %s, %s);\n",
			sqlQuote(r.Origin), sqlQuote(r.DBName), sqlQuote(r.StoreName), sqlQuote(r.Key), sqlQuote(r.Value),
		)
	}

	// 4. HTTP Cache (godeep.db hash table used by Gomium's httpcache.go)
	now := time.Now().UTC()
	freshUntil := now.Add(15 * time.Minute)
	updatedStr := now.Format(time.RFC3339Nano)
	usedBase := now.UnixMilli()
	for i, ce := range state.CacheEntries {
		if ce.URL == "" || len(ce.Body) == 0 {
			continue
		}
		metaBytes, _ := json.Marshal(struct {
			ETag         string    `json:"etag,omitempty"`
			LastModified string    `json:"last_modified,omitempty"`
			FreshUntil   time.Time `json:"fresh_until"`
			ContentType  string    `json:"content_type,omitempty"`
		}{
			ETag:         ce.ETag,
			LastModified: ce.LastModified,
			FreshUntil:   freshUntil,
			ContentType:  ce.ContentType,
		})
		h := settings.KeyHash(ce.URL)
		sz := int64(len(ce.URL) + len(metaBytes) + len(ce.Body))
		fmt.Fprintf(&b,
			"INSERT INTO hash (hash, key, meta, size, used, updated, value) VALUES (%d, %s, %s, %d, %d, %s, X'%s') ON CONFLICT (hash) DO UPDATE SET key=excluded.key, meta=excluded.meta, size=excluded.size, used=excluded.used, updated=excluded.updated, value=excluded.value;\n",
			h, sqlQuote(ce.URL), sqlQuote(string(metaBytes)), sz, usedBase+int64(i), sqlQuote(updatedStr), hex.EncodeToString(ce.Body),
		)
	}

	return b.String()
}

func sqlQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// RenderSideBySide composites chromeImg (left) and godeepImg (right) with a
// 4px divider so both screenshots can be visually inspected in one image.
func RenderSideBySide(chromeImg, godeepImg image.Image) *image.NRGBA {
	cb := chromeImg.Bounds()
	gb := godeepImg.Bounds()
	const gap = 4
	w := cb.Dx() + gap + gb.Dx()
	h := max(cb.Dy(), gb.Dy())
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Bounds(), &image.Uniform{color.NRGBA{R: 32, G: 36, B: 44, A: 255}}, image.Point{}, draw.Src)
	draw.Draw(out, image.Rect(0, 0, cb.Dx(), cb.Dy()), chromeImg, cb.Min, draw.Src)
	draw.Draw(out, image.Rect(cb.Dx()+gap, 0, cb.Dx()+gap+gb.Dx(), gb.Dy()), godeepImg, gb.Min, draw.Src)
	return out
}
