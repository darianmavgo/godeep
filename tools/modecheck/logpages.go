package main

import (
	"mime"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// logPage is a made-up page that both browsers are watched with. Each is about
// one thing, so that a difference names its cause.
type logPage struct {
	name  string
	files map[string]Answer // {other} in a body or a header is another site
	also  func(q *Seen, path string) (Answer, bool)
}

func text(kind, body string, more ...string) Answer {
	a := Answer{Status: 200, Headers: []Header{{"Content-Type", kind}}, Body: body}
	for i := 0; i+1 < len(more); i += 2 {
		a.Headers = append(a.Headers, Header{more[i], more[i+1]})
	}
	return a
}

func page(body string, more ...string) Answer {
	return text("text/html; charset=utf-8", "<!doctype html><html lang=en><meta charset=utf-8><title>t</title><link rel=icon href=data:,>"+body, more...)
}

func js(body string, more ...string) Answer { return text("text/javascript", body, more...) }

func to(address string, more ...string) Answer {
	a := Answer{Status: 302, Headers: []Header{{"Location", address}}}
	for i := 0; i+1 < len(more); i += 2 {
		a.Headers = append(a.Headers, Header{more[i], more[i+1]})
	}
	return a
}

var logPages = []logPage{
	{name: "loading", files: map[string]Answer{
		"/start": page(`<link rel=preload href=/early.js as=script><link rel=stylesheet href=/a.css><link rel=stylesheet href=/print.css media=print>
<script src=/first.js></script><script src=/defer1.js defer></script><script src=/defer2.js defer></script><script src=/async.js async></script>
<script type=module src=/module.js></script><script type=module>console.log('inline module')</script>
<body><p id=p>Text</p><script>console.log('inline', document.readyState);
document.addEventListener('DOMContentLoaded',()=>console.log('DOMContentLoaded'));addEventListener('load',()=>console.log('load'));
const s=document.createElement('script');s.src='/added.js';document.head.append(s)</script>
<img src=/there.png width=8 height=8><img src=/gone.png width=8 height=8 onerror="console.log('no image')"><img src=/lazy.png loading=lazy width=8 height=8 style="margin-top:9000px">
<iframe src=/frame.html></iframe><iframe srcdoc="<p>x"></iframe><script src=/early.js></script><script src=/last.js></script>`),
		"/a.css":       text("text/css", `@import "/b.css";@font-face{font-family:F;src:url(/font.woff2)}@font-face{font-family:G;src:url(/unused.woff2)}#p{font-family:F;background:url(/back.png)}.none{background:url(/unused.png)}`),
		"/b.css":       text("text/css", `p{color:green}`),
		"/print.css":   text("text/css", `p{color:red}`),
		"/first.js":    js(`console.log('first')`),
		"/early.js":    js(`console.log('early')`),
		"/last.js":     js(`console.log('last')`),
		"/defer1.js":   js(`console.log('defer1',document.readyState)`),
		"/defer2.js":   js(`console.log('defer2')`),
		"/async.js":    js(`console.log('async')`),
		"/added.js":    js(`console.log('added')`),
		"/module.js":   js(`import {x} from '/imported.js';console.log('module',x);import('/later.js')`),
		"/imported.js": js(`export const x=1`),
		"/later.js":    js(`console.log('later')`),
		"/frame.html":  page(`<script src=/inframe.js></script>`),
		"/inframe.js":  js(`console.log('in frame')`),
	}},
	{name: "cookies", files: map[string]Answer{
		"/start": to("/index", "Set-Cookie", "hop=1", "Set-Cookie", "hopstrict=1; SameSite=Strict"),
		"/index": page(`<img src=/deep/a.png><img src="{other}/cross.png"><img src="{other}/cross-again.png"><script src=/c.js></script>`,
			"Set-Cookie", "plain=1", "Set-Cookie", "strict=1; SameSite=Strict", "Set-Cookie", "lax=1; SameSite=Lax",
			"Set-Cookie", "none=1; SameSite=None; Secure", "Set-Cookie", "noneinsecure=1; SameSite=None", "Set-Cookie", "http=1; HttpOnly",
			"Set-Cookie", "deep=1; Path=/deep", "Set-Cookie", "__Host-good=1; Secure; Path=/", "Set-Cookie", "__Host-bad=1; Secure; Path=/deep",
			"Set-Cookie", "__Secure-bad=1", "Set-Cookie", "otherdomain=1; Domain=example.com", "Set-Cookie", "gone=1; Max-Age=0",
			"Set-Cookie", "long="+strings.Repeat("x", 4096), "Set-Cookie", "part=1; Secure; SameSite=None; Partitioned",
			"Set-Cookie", "partinsecure=1; Partitioned", "Set-Cookie", "=nameless", "Set-Cookie", "=", "Set-Cookie", "tab=a\tb", "Set-Cookie", "far=1; Max-Age=99999999999"),
		"/c.js": js(`document.cookie='s1=1';document.cookie='s2=1; HttpOnly';document.cookie='http=2';document.cookie='s3=1; SameSite=None';document.cookie='s4=1; path=/deep';
console.log(document.cookie.split('; ').map(c=>c.split('=')[0]).sort().join());
(async()=>{await fetch('/deep/data');await fetch('/data',{credentials:'omit'});await cookieStore.set('st','1');console.log((await cookieStore.getAll()).length);
await fetch('/data');location='/second'})()`),
		"/second":    page(`<script>console.log(document.cookie.split('; ').map(c=>c.split('=')[0]).sort().join())</script>`),
		"/data":      text("text/plain", "d"),
		"/deep/data": text("text/plain", "d", "Set-Cookie", "fromdata=1"),
	}, also: func(q *Seen, p string) (Answer, bool) {
		if strings.HasPrefix(p, "/cross") {
			return text("image/png", png, "Set-Cookie", "third=1; Secure; SameSite=None", "Set-Cookie", "thirdlax=1"), true
		}
		return Answer{}, false
	}},
	{name: "scripts", files: map[string]Answer{
		"/start": page(`<body><div id=d>x</div><script>throw new Error('one')</script><script>syntax error here</script><script src=/none.js onerror="console.log('no script')"></script>
<script src=/throws.js></script><script src="{other}/throws.js"></script><script src=/kind.js></script>
<script>onerror=(m,s,l,c,e)=>{console.log('onerror',m,l,c)};onunhandledrejection=e=>console.log('unhandled',String(e.reason));
setTimeout(()=>{undefinedName},1);setTimeout(()=>null.x,5);Promise.reject(new TypeError('rejected'));
console.log('log',1,'two',{a:1},[1,2],null,undefined);console.warn('warn');console.error('error');console.info('info');console.debug('debug');console.assert(false,'assert');console.log('%s is %d','five',5);
localStorage.setItem('l','1');localStorage.setItem('l','2');localStorage.l2='3';localStorage.removeItem('l2');sessionStorage.setItem('s','1');localStorage.clear();localStorage.setItem('kept','1');
const d=document.getElementById('d');for(let i=0;i<5;i++){d.style.width=i+'px';d.offsetWidth}
eval('console.log("eval")');new Function('console.log("function")')();
setTimeout(()=>console.log('timer 10'),10);setTimeout(()=>console.log('timer 0'),0);queueMicrotask(()=>console.log('microtask'));Promise.resolve().then(()=>console.log('then'));
requestAnimationFrame(()=>console.log('frame'));requestIdleCallback(()=>console.log('idle'));console.log('end')</script>`),
		"/throws.js": js(`function f(){throw new RangeError('in a file')}f()`),
		"/kind.js":   text("text/plain", `console.log('of another kind')`, "X-Content-Type-Options", "nosniff"),
	}},
	{name: "cache", files: map[string]Answer{
		"/start": page(`<script src=/run.js></script>`),
		"/run.js": js(`(async()=>{const g=async(u,o)=>{try{const r=await fetch(u,o);console.log(u,o?o.cache:'',r.status)}catch(e){console.log(u,o?o.cache:'',e.name)}};
for(const u of ['/fresh','/nostore','/nocache','/etag','/modified','/vary','/plain','/moved'])for(let i=0;i<2;i++)await g(u);
await g('/fresh',{cache:'no-store'});await g('/fresh',{cache:'reload'});await g('/fresh',{cache:'no-cache'});await g('/stale');await g('/stale',{cache:'force-cache'});await g('/none',{cache:'only-if-cached',mode:'same-origin'});
await Promise.all([g('/both'),g('/both')]);
if(!sessionStorage.again){sessionStorage.again=1;setTimeout(()=>location.reload(),50)}else if(sessionStorage.again==1){sessionStorage.again=2;setTimeout(()=>location='/next',50)}})()`, "Cache-Control", "max-age=600"),
		"/next":     page(`<script src=/run2.js></script><img src=/fresh.png>`),
		"/run2.js":  js(`fetch('/fresh').then(r=>console.log(r.status))`, "Cache-Control", "max-age=600"),
		"/fresh":    text("text/plain", "f", "Cache-Control", "max-age=600"),
		"/both":     text("text/plain", "f", "Cache-Control", "max-age=600"),
		"/nostore":  text("text/plain", "f", "Cache-Control", "no-store"),
		"/nocache":  text("text/plain", "f", "Cache-Control", "no-cache"),
		"/modified": text("text/plain", "f", "Last-Modified", "Mon, 01 Jan 2024 00:00:00 GMT"),
		"/vary":     text("text/plain", "f", "Cache-Control", "max-age=600", "Vary", "Accept"),
		"/plain":    text("text/plain", "f"),
		"/stale":    text("text/plain", "f", "Cache-Control", "max-age=0"),
		"/moved":    {Status: 301, Headers: []Header{{"Location", "/fresh"}}},
	}, also: func(q *Seen, p string) (Answer, bool) {
		if p != "/etag" {
			return Answer{}, false
		}
		if q.get("If-None-Match") == `"v1"` {
			return Answer{Status: 304, Headers: []Header{{"ETag", `"v1"`}}}, true
		}
		return text("text/plain", "e", "ETag", `"v1"`), true
	}},
	{name: "fetch", files: map[string]Answer{
		"/start": page(`<script src=/run.js></script>`),
		"/run.js": js(`(async()=>{const g=async(n,u,o)=>{try{const r=await fetch(u,o);console.log(n,r.type,r.status,r.redirected)}catch(e){console.log(n,e.name,e.message)}};
await g('same','/data');await g('post','/data',{method:'POST',body:'a=1'});await g('json','/data',{method:'PUT',headers:{'Content-Type':'application/json'},body:'{}'});
await g('no cors','{other}/closed');await g('no-cors','{other}/closed',{mode:'no-cors'});await g('open','{other}/open');await g('credentials','{other}/open',{credentials:'include'});
await g('preflight','{other}/open',{method:'PUT',headers:{'X-Own':'1'}});await g('preflight refused','{other}/closed',{method:'PUT'});await g('header refused','{other}/open',{headers:{'X-Not':'1'}});
await g('redirect','/r1');await g('redirect manual','/r1',{redirect:'manual'});await g('redirect error','/r1',{redirect:'error'});await g('redirect post','/r303',{method:'POST',body:'x'});await g('redirect 307','/r307',{method:'POST',body:'x'});
await g('redirect across','/across');await g('loop','/loop');await g('refused port','http://localhost:1/');await g('head','/data',{method:'HEAD'});await g('keepalive','/data',{keepalive:true,priority:'low'});await g('no referrer','/data',{referrerPolicy:'no-referrer'});
const a=new AbortController();a.abort();await g('aborted','/data',{signal:a.signal});
console.log('beacon',navigator.sendBeacon('/beacon','x'));
await new Promise(d=>{const x=new XMLHttpRequest();x.open('GET','/data');x.setRequestHeader('X-Requested-With','XMLHttpRequest');x.onloadend=()=>{console.log('xhr',x.status,x.readyState);d()};x.send()});
await new Promise(d=>{const e=new EventSource('/events');e.onmessage=m=>{console.log('event',m.data);e.close();d()};setTimeout(d,2000)});
const w=new Worker('/worker.js');w.onmessage=m=>console.log('worker',m.data)})()`),
		"/worker.js":  js(`fetch('/fromworker').then(r=>postMessage(r.status))`),
		"/fromworker": text("text/plain", "d"),
		"/data":       text("text/plain", "d"),
		"/beacon":     {Status: 204},
		"/events":     text("text/event-stream", "data: 1\n\n"),
		"/closed":     text("text/plain", "d"),
		"/r1":         to("/r2"),
		"/r2":         to("/data"),
		"/r303":       {Status: 303, Headers: []Header{{"Location", "/data"}}},
		"/r307":       {Status: 307, Headers: []Header{{"Location", "/data"}}},
		"/across":     to("{other}/open"),
		"/loop":       to("/loop"),
	}, also: func(q *Seen, p string) (Answer, bool) {
		if p != "/open" {
			return Answer{}, false
		}
		return text("text/plain", "o", "Access-Control-Allow-Origin", q.get("Origin"), "Access-Control-Allow-Credentials", "true",
			"Access-Control-Allow-Headers", "x-own", "Access-Control-Allow-Methods", "PUT"), true
	}},
}

func (p logPage) answer(other func() string) func(*Seen) Answer {
	return func(q *Seen) Answer {
		at, _, _ := strings.Cut(q.Path, "?")
		a, ok := p.files[at]
		if !ok && p.also != nil {
			a, ok = p.also(q, at)
		}
		if !ok {
			switch {
			case strings.HasSuffix(at, ".png") && at != "/gone.png":
				return text("image/png", png, "Cache-Control", "max-age=600")
			default:
				return Answer{Status: 404, Headers: []Header{{"Content-Type", "text/plain"}}, Body: "no"}
			}
		}
		a.Body = strings.ReplaceAll(a.Body, "{other}", other())
		a.Headers = append([]Header(nil), a.Headers...)
		for i := range a.Headers {
			a.Headers[i].Value = strings.ReplaceAll(a.Headers[i].Value, "{other}", other())
		}
		return a
	}
}

// folder answers with the files of a saved page. headers.txt, if there is one, has
// more headers for index.html, a line each.
func folder(dir string) func(*Seen) Answer {
	return func(q *Seen) Answer {
		at, _, _ := strings.Cut(q.Path, "?")
		at, err := url.PathUnescape(at)
		if at = path.Clean("/" + at); at == "/" {
			at = "/index.html"
		}
		if err == nil && filepath.IsLocal(filepath.FromSlash(at[1:])) {
			if b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(at[1:]))); err == nil {
				kind := mime.TypeByExtension(path.Ext(at))
				if kind == "" {
					kind = "application/octet-stream"
				}
				a := text(kind, string(b))
				if at == "/index.html" {
					more, _ := os.ReadFile(filepath.Join(dir, "headers.txt"))
					for line := range strings.Lines(string(more)) {
						if k, v, ok := strings.Cut(strings.TrimSpace(line), ": "); ok {
							a.Headers = append(a.Headers, Header{k, v})
						}
					}
				}
				return a
			}
		}
		return Answer{Status: 404, Headers: []Header{{"Content-Type", "text/plain"}}, Body: "no"}
	}
}
