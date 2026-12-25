package main

import (
	_ "embed"
	"strings"
)

//go:embed probe.js
var probeJS string

const index = `<!doctype html><html lang=en><head><meta charset=utf-8><title>modecheck</title>
<link rel=icon href=/icon.png><link rel=stylesheet href=/style.css>
<script src=/script.js></script><script src=/deferred.js defer></script><script type=module src=/module.js></script>
<link rel=prefetch href=/ahead.html><link rel=prefetch as=document href=/ahead-page.html><link rel=prefetch as=script href=/ahead.js><link rel=prefetch href="{other}/ahead-cross.html"><link rel=prefetch crossorigin href="{other}/ahead-cors.js">
<script type=speculationrules>{"prefetch":[{"urls":["/rule.html"]},{"urls":["{other}/rule-cross.html"]},{"urls":["/rule-tag.html"],"tag":"a","referrer_policy":"no-referrer"}]}</script>
</head><body><p id=text>Text</p><img src=/image.png width=8 height=8><iframe src=/frame.html></iframe>
<iframe src="{other}/frame-cross.html"></iframe><img src="{other}/image-cross.png" width=8 height=8>
<form id=f method=post action=/posted><input name=a value="1 2"></form>
<script src=/probe.js></script></body></html>`

// site answers what a browser asks for: the same to every browser.
func site(rec *Record, other func(secure bool) string) func(*Seen) Answer {
	html := Header{"Content-Type", "text/html; charset=utf-8"}
	return func(q *Seen) Answer {
		rec.add(q)
		path, _, _ := strings.Cut(q.Path, "?")
		switch path {
		case "/start":
			return Answer{302, []Header{{"Location", "/index.html"}, {"Set-Cookie", "hop=1"}}, ""}
		case "/index.html":
			return Answer{200, []Header{html,
				{"Accept-CH", "Sec-CH-UA-Arch, Sec-CH-UA-Bitness, Sec-CH-UA-Full-Version-List, Sec-CH-UA-Model, Sec-CH-UA-Platform-Version, Sec-CH-UA-WoW64, Sec-CH-UA-Form-Factors, Sec-CH-UA-Full-Version, Device-Memory, DPR, Viewport-Width, Sec-CH-Prefers-Color-Scheme"},
				{"Set-Cookie", "plain=1"}, {"Set-Cookie", "strict=1; SameSite=Strict"}, {"Set-Cookie", "lax=1; SameSite=Lax; Path=/"},
				{"Set-Cookie", "none=1; SameSite=None; Secure"}, {"Set-Cookie", "http=1; HttpOnly"}, {"Set-Cookie", "deep=1; Path=/api"},
				{"Set-Cookie", "bad=1; SameSite=None"}, {"Set-Cookie", "__Host-h=1; Secure; Path=/"}, {"Set-Cookie", "__Secure-s=1"},
				{"Speculation-Rules", "\"/rules.json\", \"/rules-gone.json\""}, {"Set-Cookie", "old=1; Max-Age=0"}, {"Set-Cookie", "far=1; Max-Age=99999999999"},
			}, strings.ReplaceAll(index, "{other}", other(q.Secure))}
		case "/style.css":
			return Answer{200, []Header{{"Content-Type", "text/css"}, {"Cache-Control", "max-age=600"}}, `@font-face{font-family:F;src:url(/font.woff2)}#text{font-family:F;background:url(/background.png)}`}
		case "/script.js", "/deferred.js", "/module.js", "/ahead.js", "/ahead-cors.js":
			return Answer{200, []Header{{"Content-Type", "text/javascript"}, {"Cache-Control", "max-age=600"}}, "1"}
		case "/probe.js":
			return Answer{200, []Header{{"Content-Type", "text/javascript"}}, strings.ReplaceAll(probeJS, "{other}", other(q.Secure))}
		case "/worker.js":
			return Answer{200, []Header{{"Content-Type", "text/javascript"}}, `postMessage(JSON.stringify([navigator.userAgent,navigator.platform,navigator.hardwareConcurrency,navigator.languages,navigator.deviceMemory]))`}
		case "/frame.html", "/frame-cross.html", "/linked.html", "/ahead.html", "/ahead-page.html", "/ahead-cross.html", "/rule.html", "/rule-cross.html", "/rule-tag.html", "/rule-file.html":
			return Answer{200, []Header{html}, "<!doctype html><title>frame</title>x"}
		case "/rules.json":
			return Answer{200, []Header{{"Content-Type", "application/speculationrules+json"}, {"Cache-Control", "max-age=600"}}, `{"tag":"file","prefetch":[{"urls":["/rule-file.html"]}]}`}
		case "/posted":
			return Answer{200, []Header{html}, "<!doctype html><title>posted</title><script src=/after.js></script>"}
		case "/after.js":
			return Answer{200, []Header{{"Content-Type", "text/javascript"}}, "fetch('/end',{method:'POST',body:'x'})"}
		case "/api/cached":
			return Answer{200, []Header{{"Content-Type", "text/plain"}, {"Cache-Control", "max-age=600"}, {"Vary", "Accept"}}, "c"}
		case "/api/etag":
			if q.get("If-None-Match") != "" {
				return Answer{304, []Header{{"ETag", `"v1"`}}, ""}
			}
			return Answer{200, []Header{{"Content-Type", "text/plain"}, {"ETag", `"v1"`}, {"Last-Modified", "Mon, 01 Jan 2024 00:00:00 GMT"}, {"Cache-Control", "no-cache"}}, "e"}
		case "/api/events":
			return Answer{200, []Header{{"Content-Type", "text/event-stream"}}, "data: 1\n\n"}
		case "/api/cors":
			return Answer{200, []Header{{"Content-Type", "application/json"}, {"Access-Control-Allow-Origin", q.get("Origin")},
				{"Access-Control-Allow-Credentials", "true"}, {"Access-Control-Allow-Headers", "x-own, content-type"}, {"Access-Control-Allow-Methods", "PUT"}}, "{}"}
		case "/report":
			select {
			case rec.Report <- q.Body:
			default:
			}
			return Answer{200, []Header{{"Content-Type", "text/plain"}}, "ok"}
		case "/end":
			return Answer{200, []Header{{"Content-Type", "text/plain"}}, "ok"}
		}
		if strings.HasSuffix(path, ".png") {
			return Answer{200, []Header{{"Content-Type", "image/png"}, {"Cache-Control", "max-age=600"}}, png}
		}
		return Answer{404, []Header{{"Content-Type", "text/plain"}}, "no"}
	}
}

// png is one grey pixel.
const png = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x00\x00\x00\x00:~\x9bU\x00\x00\x00\nIDATx\x9cch\x00\x00\x00\x82\x00\x81w\xcdr\xb6\x00\x00\x00\x00IEND\xaeB`\x82"
