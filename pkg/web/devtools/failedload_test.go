package devtools

import "testing"

// TestFailedLoads: the log tells of each file that couldn't be loaded, and why. O is the same
// server by another name.
func TestFailedLoads(t *testing.T) {
	add := func(s string) string {
		return `run { const e = document.createElement("` + s + `; document.body.append(e) }`
	}
	like(t, "failedload", map[string]string{
		"/":       `<!doctype html><title>Top</title><link rel=icon href=data:,><script>var O = location.origin.replace("127.0.0.1", "localhost")</script><p>Text`,
		"/ok.css": "p{}", "/ok.js": "1", "/ok.png": "1", "/ok.webm": "1", "/ok.woff2": "1",
	},
		"Log.enable {}",
		add(`img"); e.src = "/none.png"`),
		add(`video"); e.src = "/none.webm"`),
		add(`audio"); e.src = "/none.wav"`),
		`run fetch("/none.json")`,
		`run { const x = new XMLHttpRequest; x.open("GET", "/none.txt"); x.send() }`,
		`run new FontFace("a", "url(/none.woff2)").load().catch(() => 0)`,
		`run new Worker("/worker.js")`,
		add(`script"); e.type = "module"; e.textContent = "import '/none.mjs'"`),
		add(`iframe"); e.src = "/noframe"`),
		add(`img"); e.src = "http://127.0.0.1:1/a.png"`),
		add(`script"); e.src = "http://127.0.0.1:1/a.js"`),
		add(`link"); e.rel = "stylesheet"; e.href = "http://127.0.0.1:1/a.css"`),
		add(`video"); e.src = "http://127.0.0.1:1/a.webm"`),
		add(`iframe"); e.src = "http://127.0.0.1:1/frame"`),
		`run fetch("http://127.0.0.1:1/a.json").catch(() => 0)`,
		`run fetch("http://127.0.0.1:1/b.json", {mode: "no-cors"}).catch(() => 0)`,
		`run { const x = new XMLHttpRequest; x.open("GET", "http://127.0.0.1:1/a.txt"); x.send() }`,
		`run { const c = new AbortController; fetch("/ok.css", {signal: c.signal}).catch(() => 0); c.abort() }`,
		`run new EventSource("/none.events")`,
		`run new EventSource("/ok.css")`,
		`run navigator.sendBeacon("http://127.0.0.1:1/beacon", "x")`,
		`run new EventSource(O + "/ok.css")`,
		`run fetch(O + "/ok.css").catch(() => 0)`,
		`run { const x = new XMLHttpRequest; x.open("GET", O + "/ok.css"); x.send() }`,
		add(`img"); e.crossOrigin = ""; e.src = O + "/ok.png"`),
		add(`script"); e.crossOrigin = ""; e.src = O + "/ok.js"`),
		add(`link"); e.crossOrigin = ""; e.rel = "stylesheet"; e.href = O + "/ok.css"`),
		add(`video"); e.crossOrigin = ""; e.src = O + "/ok.webm"`),
		`run new FontFace("b", "url(" + O + "/ok.woff2)").load().catch(() => 0)`,
	)
}
