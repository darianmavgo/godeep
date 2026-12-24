package content

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
	"godeep/pkg/web/js"
)

// serviceWorker is a single registered W3C Service Worker mapped 1-to-1 to a
// supervised goroutine owning its own QuickJS runtime and channel mailbox.
type serviceWorker struct {
	id        int
	scriptURL string
	scope     string
	state     string
	page      *Page
	ctx       context.Context
	cancel    context.CancelFunc
	ch        chan swCmd
	done      chan struct{}
}

type swCmd struct {
	kind       string // "fetch", "message", "unregister"
	method     string
	url        string
	mode       string // of the page's request, as are the credentials
	creds      string
	headers    map[string]string
	body       []byte
	dataJSON   string
	fetchReply chan swFetchReply
	errReply   chan error
}

type swFetchReply struct {
	handled bool
	res     *fetch.Response
	err     error
}

const swGlobalPrelude = `
(() => {
  const g = globalThis;
  g.self = g;

  // Bodies cross to Go and back as base64, for they may be any bytes.
  const toB64 = (u8) => { let s = ""; for (let i = 0; i < u8.length; i += 4096) s += String.fromCharCode(...u8.subarray(i, i + 4096)); return btoa(s); };
  const fromB64 = (b) => Uint8Array.from(atob(b), (c) => c.charCodeAt(0));

  class ExtendableEvent extends Event {
    constructor(type, init) {
      super(type, init);
      this._promises = [];
    }
    waitUntil(p) {
      if (p && typeof p.then === "function") this._promises.push(p);
    }
  }
  class FetchEvent extends ExtendableEvent {
    constructor(type, init) {
      super(type, init);
      init = init || {};
      this.request = init.request || new Request("");
      this.clientId = init.clientId || "client-1";
      this.resultingClientId = "";
      this._respondPromise = null;
      this._responded = false;
    }
    respondWith(r) {
      if (this._responded) throw new DOMException("Already responded", "InvalidStateError");
      this._responded = true;
      this._respondPromise = Promise.resolve(r);
    }
  }
  g.ExtendableEvent = ExtendableEvent;
  g.FetchEvent = FetchEvent;

  const clientObj = {
    id: "client-1",
    type: "window",
    url: g.__swScope || "",
    frameType: "top-level",
    postMessage(data) {
      if (typeof g.__swClientPostMessage === "function") {
        g.__swClientPostMessage(JSON.stringify(data === undefined ? null : data));
      }
    },
  };
  g.clients = {
    claim() { return Promise.resolve(); },
    matchAll() { return Promise.resolve([clientObj]); },
    get(id) { return Promise.resolve(id === clientObj.id ? clientObj : undefined); },
    openWindow() { return Promise.resolve(null); },
  };
  g.skipWaiting = () => Promise.resolve();
  g.registration = {
    scope: g.__swScope || "",
    active: { scriptURL: g.__swScriptURL || "", state: "activated" },
    installing: null,
    waiting: null,
    update() { return Promise.resolve(g.registration); },
    unregister() { return Promise.resolve(true); },
  };

  g.importScripts = (...urls) => {
    for (const u of urls) {
      if (typeof g.__swImportScript === "function") {
        const src = g.__swImportScript(String(u));
        if (typeof src === "string" && src) (0, eval)(src);
      }
    }
  };

  // Override fetch inside the Service Worker so it calls Go's fetcher directly
  // without re-entering Service Worker interception.
  g.fetch = (input, init) => {
    try {
      const req = input instanceof Request ? input : new Request(input, init);
      const hdrs = {};
      if (req.headers && typeof req.headers.forEach === "function") {
        req.headers.forEach((v, k) => { hdrs[k] = v; });
      }
      const sent = req._body;
      const body64 = !sent ? "" : toB64(sent.bytes ? sent.bytes : new TextEncoder().encode(sent.text || ""));
      const raw = g.__swFetchSync(req.method || "GET", req.url || "", JSON.stringify(hdrs), body64, req.mode, req.credentials);
      const parsed = JSON.parse(raw);
      if (!parsed.ok) return Promise.reject(new TypeError(parsed.err || "Failed to fetch"));
      const body = parsed.bodyB64 ? fromB64(parsed.bodyB64) : (parsed.body || "");
      const opaque = parsed.type === "opaque", status = opaque ? 200 : parsed.status || 200;
      const resp = new Response(opaque || [204, 205, 304].includes(status) ? null : body, { status, headers: parsed.headers || {} });
      if (parsed.type) resp._r.type = parsed.type;
      if (opaque) resp._r.status = 0;
      Object.defineProperty(resp, "url", { value: parsed.url || req.url || "", configurable: true });
      return Promise.resolve(resp);
    } catch (e) {
      return Promise.reject(e);
    }
  };

  g.__swLifecycleDone = false;
  g.__swLifecycleErr = "";
  g.__swRunLifecycle = (type) => {
    g.__swLifecycleDone = false;
    g.__swLifecycleErr = "";
    const ev = new ExtendableEvent(type);
    const handler = g["on" + type];
    try {
      if (typeof handler === "function") handler.call(g, ev);
      g.dispatchEvent(ev);
    } catch (e) {
      g.__swLifecycleErr = String(e && e.message ? e.message : e);
      g.__swLifecycleDone = true;
      return;
    }
    Promise.all(ev._promises).then(
      () => { g.__swLifecycleDone = true; },
      (e) => { g.__swLifecycleErr = String(e && e.message ? e.message : e); g.__swLifecycleDone = true; }
    );
  };

  g.__swFetchDone = false;
  g.__swFetchResult = "";
  g.__swRunFetch = (method, url, hdrJSON, body64, mode, credentials) => {
    g.__swFetchDone = false;
    g.__swFetchResult = "";
    let hdrs = {};
    try { hdrs = JSON.parse(hdrJSON || "{}"); } catch (_) {}
    const init = { method: method || "GET", headers: hdrs, mode, credentials };
    if (body64 && init.method !== "GET" && init.method !== "HEAD") init.body = fromB64(body64);
    const req = new Request(url, init);
    const ev = new FetchEvent("fetch", { request: req, clientId: "client-1" });
    try {
      if (typeof g.onfetch === "function") g.onfetch.call(g, ev);
      g.dispatchEvent(ev);
    } catch (e) {
      g.__swFetchResult = JSON.stringify({ handled: false, err: String(e) });
      g.__swFetchDone = true;
      return;
    }
    if (!ev._responded || !ev._respondPromise) {
      g.__swFetchResult = JSON.stringify({ handled: false });
      g.__swFetchDone = true;
      return;
    }
    ev._respondPromise.then((resp) => {
      if (!resp || resp.type === "error") {
        g.__swFetchResult = JSON.stringify({ handled: false });
        g.__swFetchDone = true;
        return;
      }
      const outHdrs = {};
      if (resp.headers && typeof resp.headers.forEach === "function") {
        resp.headers.forEach((v, k) => { outHdrs[k] = v; });
      }
      const finish = (bytes) => {
        g.__swFetchResult = JSON.stringify({
          handled: true,
          status: resp.status || 200,
          url: resp.url || url,
          headers: outHdrs,
          bodyB64: bytes ? toB64(new Uint8Array(bytes)) : "",
          type: resp.type === "default" ? "" : resp.type,
        });
        g.__swFetchDone = true;
      };
      if (typeof resp.arrayBuffer === "function") {
        resp.arrayBuffer().then(finish, (e) => {
          g.__swFetchResult = JSON.stringify({ handled: true, status: 500, url, headers: {}, body: "", err: String(e) });
          g.__swFetchDone = true;
        });
      } else {
        finish("");
      }
    }, (e) => {
      g.__swFetchResult = JSON.stringify({ handled: false, err: String(e) });
      g.__swFetchDone = true;
    });
  };

  g.__swRunMessage = (dataJSON) => {
    let data = null;
    try { data = JSON.parse(dataJSON); } catch (_) { data = dataJSON; }
    const ev = new MessageEvent("message", { data, origin: g.__swOrigin || "", source: clientObj });
    if (typeof g.onmessage === "function") g.onmessage.call(g, ev);
    g.dispatchEvent(ev);
  };
})();
`

func (sw *serviceWorker) run(scriptSrc string, initReply chan<- error) {
	defer close(sw.done)
	rt, err := js.New(js.Options{})
	if err != nil {
		initReply <- err
		return
	}
	defer rt.Close()
	rt.TaskTimeout = 5 * time.Second
	swDoc, _ := dom.ParseString("")
	js.BindDOM(rt, swDoc, nil)
	if err := rt.RunPrelude(); err != nil {
		initReply <- fmt.Errorf("service worker runtime prelude: %w", err)
		return
	}

	origin := ""
	if u, err := url.Parse(sw.scriptURL); err == nil && u.Scheme != "" && u.Host != "" {
		origin = u.Scheme + "://" + u.Host
	}
	cfgJSON, _ := json.Marshal(map[string]string{
		"scope":     sw.scope,
		"scriptURL": sw.scriptURL,
		"origin":    origin,
	})
	_ = rt.Eval(fmt.Sprintf(`(() => { const c = %s; globalThis.__swScope = c.scope; globalThis.__swScriptURL = c.scriptURL; globalThis.__swOrigin = c.origin; })();`, string(cfgJSON)), "sw-config.js")

	_ = rt.Register("__swClientPostMessage", func(a []any) (any, error) {
		if len(a) == 0 || sw.page == nil {
			return nil, nil
		}
		dataJSON := fmt.Sprint(a[0])
		pageRT := sw.page.Runtime
		if pageRT == nil {
			return nil, nil
		}
		pageRT.Post(func() {
			_, _ = pageRT.Call("__swClientMsg", sw.id, dataJSON)
		})
		return nil, nil
	})

	_ = rt.Register("__swImportScript", func(a []any) (any, error) {
		if len(a) == 0 || sw.page == nil || sw.page.fetcher == nil {
			return "", nil
		}
		ref := fmt.Sprint(a[0])
		base, _ := url.Parse(sw.scriptURL)
		u, err := url.Parse(ref)
		if err != nil {
			return "", err
		}
		if base != nil {
			u = base.ResolveReference(u)
		}
		res, err := sw.page.fetcher.Do(sw.page.withTop(sw.ctx), fetch.Request{Method: http.MethodGet, URL: u.String(), Dest: "script", Mode: "no-cors", InitiatorOrigin: sw.page.initiator()})
		if err != nil {
			return "", err
		}
		return string(res.Body), nil
	})

	_ = rt.Register("__swFetchSync", func(a []any) (any, error) {
		if len(a) < 4 || sw.page == nil || sw.page.fetcher == nil {
			return `{"ok":false,"err":"no fetcher"}`, nil
		}
		method := strings.ToUpper(strings.TrimSpace(fmt.Sprint(a[0])))
		if method == "" {
			method = http.MethodGet
		}
		rawURL := fmt.Sprint(a[1])
		hdrJSON := fmt.Sprint(a[2])
		body, err := base64.StdEncoding.DecodeString(fmt.Sprint(a[3]))
		if err != nil {
			return `{"ok":false,"err":"Failed to fetch"}`, nil
		}
		base, _ := url.Parse(sw.scriptURL)
		u, err := url.Parse(rawURL)
		if err != nil {
			b, _ := json.Marshal(map[string]any{"ok": false, "err": err.Error()})
			return string(b), nil
		}
		if base != nil {
			u = base.ResolveReference(u)
		}
		hdr := make(http.Header)
		if hdrJSON != "" && hdrJSON != "{}" {
			var m map[string]string
			if json.Unmarshal([]byte(hdrJSON), &m) == nil {
				for k, v := range m {
					if !fetch.ForbiddenHeader(k, v) {
						hdr.Set(k, v)
					}
				}
			}
		}
		mode, creds := "cors", "same-origin"
		if len(a) > 5 {
			if m := fmt.Sprint(a[4]); m == "no-cors" || m == "same-origin" {
				mode = m
			}
			if c := fmt.Sprint(a[5]); c == "omit" || c == "include" {
				creds = c
			}
		}
		res, err := sw.page.fetcher.Do(sw.page.withTop(sw.ctx), fetch.Request{
			Method:          method,
			URL:             u.String(),
			Header:          hdr,
			Body:            body,
			Credentials:     creds,
			InitiatorOrigin: sw.page.initiator(),
			Mode:            mode,
			Dest:            "empty",
		})
		var bad *fetch.StatusError // an answer all the same
		if err != nil && !(errors.As(err, &bad) && res != nil) {
			b, _ := json.Marshal(map[string]any{"ok": false, "err": "Failed to fetch"})
			return string(b), nil
		}
		outHdr := map[string]string{}
		if res.Type == "opaque" {
			return `{"ok":true,"type":"opaque"}`, nil
		}
		for k, vs := range fetch.Readable(res.Type, res.Header, creds == "include") {
			if len(vs) > 0 {
				outHdr[strings.ToLower(k)] = strings.Join(vs, ", ")
			}
		}
		out := map[string]any{
			"ok":      true,
			"status":  res.StatusCode,
			"type":    res.Type,
			"url":     res.URL,
			"headers": outHdr,
		}
		if utf8.Valid(res.Body) {
			out["body"] = string(res.Body)
		} else {
			out["bodyB64"] = base64.StdEncoding.EncodeToString(res.Body)
		}
		b, _ := json.Marshal(out)
		return string(b), nil
	})

	if err := rt.Eval(swGlobalPrelude, "sw-prelude.js"); err != nil {
		initReply <- fmt.Errorf("service worker prelude: %w", err)
		return
	}
	if err := rt.Eval(scriptSrc, sw.scriptURL); err != nil {
		initReply <- fmt.Errorf("service worker eval: %w", err)
		return
	}
	rt.Tick(false)

	runLifecycle := func(name string) error {
		if _, err := rt.Call("__swRunLifecycle", name); err != nil {
			return err
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			rt.Tick(false)
			if v, _ := rt.EvalAny(`!!globalThis.__swLifecycleDone`); v == true {
				if errV, _ := rt.EvalAny(`globalThis.__swLifecycleErr || ""`); errV != nil {
					if errStr, ok := errV.(string); ok && errStr != "" {
						return errors.New(errStr)
					}
				}
				return nil
			}
			select {
			case <-sw.ctx.Done():
				return sw.ctx.Err()
			case <-time.After(5 * time.Millisecond):
			}
		}
		return nil
	}

	if err := runLifecycle("install"); err != nil {
		initReply <- fmt.Errorf("service worker install: %w", err)
		return
	}
	if err := runLifecycle("activate"); err != nil {
		initReply <- fmt.Errorf("service worker activate: %w", err)
		return
	}
	sw.state = "activated"
	initReply <- nil

	// Main 1-to-1 goroutine event loop for this Service Worker.
	for {
		select {
		case <-sw.ctx.Done():
			return
		case cmd := <-sw.ch:
			switch cmd.kind {
			case "fetch":
				cmd.fetchReply <- sw.execFetch(rt, cmd)
			case "message":
				_, err := rt.Call("__swRunMessage", cmd.dataJSON)
				rt.Tick(false)
				if cmd.errReply != nil {
					cmd.errReply <- err
				}
			case "unregister":
				sw.state = "redundant"
				if cmd.errReply != nil {
					cmd.errReply <- nil
				}
				return
			}
		}
	}
}

func (sw *serviceWorker) execFetch(rt *js.Runtime, cmd swCmd) swFetchReply {
	hb, _ := json.Marshal(cmd.headers)
	if _, err := rt.Call("__swRunFetch", cmd.method, cmd.url, string(hb), base64.StdEncoding.EncodeToString(cmd.body), cmd.mode, cmd.creds); err != nil {
		return swFetchReply{handled: false, err: err}
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rt.Tick(false)
		if v, _ := rt.EvalAny(`!!globalThis.__swFetchDone`); v == true {
			raw, _ := rt.EvalAny(`globalThis.__swFetchResult || ""`)
			s, _ := raw.(string)
			var parsed struct {
				Handled bool              `json:"handled"`
				Status  int               `json:"status"`
				URL     string            `json:"url"`
				Headers map[string]string `json:"headers"`
				Body    []byte            `json:"bodyB64"`
				Type    string            `json:"type"`
				Err     string            `json:"err"`
			}
			if json.Unmarshal([]byte(s), &parsed) != nil || !parsed.Handled {
				return swFetchReply{handled: false}
			}
			hdr := make(http.Header)
			for k, v := range parsed.Headers {
				hdr.Set(k, v)
			}
			status := parsed.Status
			if status == 0 {
				status = http.StatusOK
			}
			finalURL := parsed.URL
			if finalURL == "" {
				finalURL = cmd.url
			}
			return swFetchReply{
				handled: true,
				res: &fetch.Response{
					StatusCode: status,
					URL:        finalURL,
					Header:     hdr,
					Body:       parsed.Body,
					Type:       parsed.Type,
				},
			}
		}
		select {
		case <-sw.ctx.Done():
			return swFetchReply{handled: false, err: sw.ctx.Err()}
		case <-time.After(5 * time.Millisecond):
		}
	}
	return swFetchReply{handled: false}
}

func (sw *serviceWorker) handleFetch(ctx context.Context, method, rawURL, mode, creds string, reqHeader http.Header, body []byte) (*fetch.Response, bool) {
	hdrs := make(map[string]string, len(reqHeader))
	for k, vs := range reqHeader {
		if len(vs) > 0 {
			hdrs[strings.ToLower(k)] = strings.Join(vs, ", ")
		}
	}
	reply := make(chan swFetchReply, 1)
	cmd := swCmd{
		kind:       "fetch",
		method:     method,
		url:        rawURL,
		mode:       mode,
		creds:      creds,
		headers:    hdrs,
		body:       body,
		fetchReply: reply,
	}
	select {
	case sw.ch <- cmd:
	case <-ctx.Done():
		return nil, false
	case <-sw.done:
		return nil, false
	}
	select {
	case r := <-reply:
		return r.res, r.handled
	case <-ctx.Done():
		return nil, false
	case <-sw.done:
		return nil, false
	}
}

func (p *Page) registerServiceWorker(ctx context.Context, scriptRef, scopeOpt string) (*serviceWorker, error) {
	if p == nil || p.fetcher == nil {
		return nil, errors.New("serviceWorker: no fetcher")
	}
	u, err := url.Parse(strings.TrimSpace(scriptRef))
	if err != nil {
		return nil, err
	}
	if p.Base != nil {
		u = p.Base.ResolveReference(u)
	}
	if !p.sameOrigin(u) {
		return nil, errors.New("SecurityError: Service Worker script must be same-origin")
	}
	if err := p.allowed(p.csp, fetch.CSPUse{Directive: "worker-src", URL: u, Dynamic: true}); err != nil {
		return nil, errors.New("SecurityError: " + err.Error())
	}
	var scopeURL *url.URL
	if strings.TrimSpace(scopeOpt) != "" {
		su, err := url.Parse(strings.TrimSpace(scopeOpt))
		if err != nil {
			return nil, err
		}
		if p.Base != nil {
			su = p.Base.ResolveReference(su)
		}
		if !p.sameOrigin(su) {
			return nil, errors.New("SecurityError: Service Worker scope must be same-origin")
		}
		scopeURL = su
	} else {
		dir := path.Dir(u.Path)
		if !strings.HasSuffix(dir, "/") {
			dir += "/"
		}
		cp := *u
		cp.Path = dir
		cp.RawQuery = ""
		cp.Fragment = ""
		scopeURL = &cp
	}

	res, err := p.fetcher.Do(p.withTop(ctx), fetch.Request{Method: http.MethodGet, URL: u.String(), Dest: "serviceworker"})
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("TypeError: Service Worker script returned HTTP %d", res.StatusCode)
	}

	swCtx, swCancel := context.WithCancel(p.ctxOrBG())
	p.swMu.Lock()
	p.nextSWID++
	id := p.nextSWID
	p.swMu.Unlock()

	sw := &serviceWorker{
		id:        id,
		scriptURL: u.String(),
		scope:     scopeURL.String(),
		state:     "installing",
		page:      p,
		ctx:       swCtx,
		cancel:    swCancel,
		ch:        make(chan swCmd, 32),
		done:      make(chan struct{}),
	}

	initReply := make(chan error, 1)
	if p.spawn != nil {
		p.spawn(func(context.Context) { sw.run(string(res.Body), initReply) })
	} else {
		go sw.run(string(res.Body), initReply)
	}

	select {
	case err := <-initReply:
		if err != nil {
			swCancel()
			return nil, err
		}
	case <-ctx.Done():
		swCancel()
		return nil, ctx.Err()
	}

	// Replace any existing worker for the same scope.
	p.swMu.Lock()
	if p.sws == nil {
		p.sws = map[int]*serviceWorker{}
	}
	for oldID, old := range p.sws {
		if old.scope == sw.scope {
			delete(p.sws, oldID)
			old.cancel()
		}
	}
	p.sws[sw.id] = sw
	p.swMu.Unlock()
	return sw, nil
}

func (p *Page) matchServiceWorker(rawURL string) *serviceWorker {
	if p == nil {
		return nil
	}
	p.swMu.Lock()
	defer p.swMu.Unlock()
	var best *serviceWorker
	for _, sw := range p.sws {
		if sw.state != "activated" {
			continue
		}
		if strings.HasPrefix(rawURL, sw.scope) {
			if best == nil || len(sw.scope) > len(best.scope) {
				best = sw
			}
		}
	}
	return best
}

func (p *Page) unregisterServiceWorker(id int) bool {
	if p == nil {
		return false
	}
	p.swMu.Lock()
	sw, ok := p.sws[id]
	if ok {
		delete(p.sws, id)
	}
	p.swMu.Unlock()
	if !ok {
		return false
	}
	errReply := make(chan error, 1)
	select {
	case sw.ch <- swCmd{kind: "unregister", errReply: errReply}:
		<-errReply
	case <-sw.done:
	}
	sw.cancel()
	<-sw.done
	return true
}

func (p *Page) closeServiceWorkers() {
	if p == nil {
		return
	}
	p.swMu.Lock()
	all := p.sws
	p.sws = nil
	p.swMu.Unlock()
	for _, sw := range all {
		sw.cancel()
	}
	for _, sw := range all {
		<-sw.done
	}
}

func (p *Page) handleSWOp(a []any) (any, error) {
	if len(a) == 0 {
		return nil, nil
	}
	op := fmt.Sprint(a[0])
	switch op {
	case "register":
		if len(a) < 4 {
			return false, nil
		}
		reqID := toIntAny(a[1])
		scriptURL := fmt.Sprint(a[2])
		scopeOpt := ""
		if a[3] != nil {
			scopeOpt = fmt.Sprint(a[3])
		}
		rt := p.Runtime
		if rt == nil {
			return false, nil
		}
		rt.Begin()
		ctx := p.ctxOrBG()
		run := func(c context.Context) {
			sw, err := p.registerServiceWorker(c, scriptURL, scopeOpt)
			rt.Post(func() {
				defer rt.Done()
				if err != nil {
					_, _ = rt.Call("__swRegDone", reqID, false, 0, "", "", err.Error())
					return
				}
				_, _ = rt.Call("__swRegDone", reqID, true, sw.id, sw.scriptURL, sw.scope, "")
			})
		}
		if p.spawn != nil {
			p.spawn(run)
		} else {
			go run(ctx)
		}
		return true, nil

	case "postMessage":
		if len(a) < 3 {
			return false, nil
		}
		id := toIntAny(a[1])
		dataJSON := fmt.Sprint(a[2])
		p.swMu.Lock()
		sw := p.sws[id]
		p.swMu.Unlock()
		if sw == nil {
			return false, nil
		}
		select {
		case sw.ch <- swCmd{kind: "message", dataJSON: dataJSON}:
			return true, nil
		case <-sw.done:
			return false, nil
		}

	case "unregister":
		if len(a) < 2 {
			return false, nil
		}
		return p.unregisterServiceWorker(toIntAny(a[1])), nil
	}
	return nil, nil
}
