package content

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// outOf opens a page whose script puts what it finds in #out, and gives that.
func outOf(t *testing.T, script string, h http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			h(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<body><p id=out>-</p><script>(async () => {`+script+`})().catch((e) => String(e)).then((v) => { document.getElementById("out").textContent = v; });</script>`)
	}))
	t.Cleanup(srv.Close)
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	text := "-"
	for end := time.Now().Add(10 * time.Second); text == "-" && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		p.Tick()
		text = p.Doc.ByID("out").TextContent()
	}
	return text
}

// A source gets events as they come, and connects again with the last one's id.
func TestEventSource(t *testing.T) {
	got := outOf(t, `
		const s = new EventSource("/events"), out = [];
		s.onopen = () => out.push("open" + s.readyState);
		s.onerror = () => out.push("error" + s.readyState);
		s.onmessage = (e) => out.push(e.data + "/" + e.lastEventId + "/" + (e.origin === location.origin));
		return new Promise((resolve) => s.addEventListener("bye", (e) => { s.close(); out.push(e.data, s.readyState); resolve(out.join(" ")); }));`,
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			if id := r.Header.Get("Last-Event-ID"); id != "" {
				_, _ = io.WriteString(w, "event: bye\ndata: after-"+id+"\n\n")
				return
			}
			_, _ = io.WriteString(w, ": hello\nretry: 10\nid: 7\ndata: a\ndata: b\r")
			w.(http.Flusher).Flush()
			_, _ = io.WriteString(w, "\n\r\ndata: lost")
		})
	if want := "open1 a\nb/7/true error0 open1 after-7 2"; got != want {
		t.Errorf("the page got %q, want %q", got, want)
	}
}

func TestEventParser(t *testing.T) {
	in := "\xEF\xBB\xBFdata:x\n\nid:1\x00\nevent: k\ndata\ndata: y\r\rretry: 5a\nretry: 20\ndata: end"
	for size := 1; size < len(in); size++ {
		var got []string
		p := &eventParser{event: func(kind, data, id string) { got = append(got, fmt.Sprintf("%s|%s|%s", kind, data, id)) }}
		p.reset()
		for rest := in; rest != ""; {
			n := min(size, len(rest))
			if err := p.write([]byte(rest[:n])); err != nil {
				t.Fatal(err)
			}
			rest = rest[n:]
		}
		if want := []string{"message|x|", "k|\ny|"}; !reflect.DeepEqual(got, want) || p.retry != 20*time.Millisecond {
			t.Fatalf("in parts of %d: %q, retry %v", size, got, p.retry)
		}
	}
}

// Locks go to those who ask in order, and shared ones together.
func TestWebLocks(t *testing.T) {
	got := outOf(t, `
		const out = [], locks = navigator.locks;
		let free;
		const first = locks.request("a", async (l) => { out.push(l.name + l.mode); await new Promise((r) => { free = r; }); return "one"; });
		const others = ["shared", "shared", "exclusive"].map((mode, i) => locks.request("a", { mode }, () => { out.push(i); }));
		await locks.request("a", { ifAvailable: true }, (l) => { out.push(l); });
		const q = await locks.query();
		out.push(q.held.length, q.pending.length);
		free();
		out.push(await first);
		await Promise.all(others);
		const lost = locks.request("a", () => new Promise(() => {})).catch((e) => e.name);
		await locks.request("a", { steal: true }, () => {});
		out.push(await lost, (await locks.query()).held.length);
		return out.join(" ");`, http.NotFound)
	if want := "aexclusive  1 3 one 0 1 2 AbortError 0"; got != want {
		t.Errorf("the page got %q, want %q", got, want)
	}
}

// A synchronous request has its answer when send returns.
func TestSynchronousXHR(t *testing.T) {
	got := outOf(t, `
		const x = new XMLHttpRequest(), out = [];
		x.onreadystatechange = () => out.push(x.readyState);
		x.onload = () => out.push("load");
		x.open("POST", "/echo?a b", false);
		x.setRequestHeader("X-One", "1");
		x.send("héllo");
		out.push(x.status, x.responseText, x.getResponseHeader("x-two"));
		x.open("GET", "http://127.0.0.1:1/", false);
		try { x.send(); } catch (e) { out.push(e.name); }
		return out.join(" ");`,
		func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			w.Header().Set("X-Two", r.Header.Get("X-One")+"2")
			w.Header().Set("Content-Type", "text/plain;charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, strings.Join([]string{r.Method, r.URL.RawQuery, string(b)}, "|"))
		})
	if want := "1 4 load 404 POST|a%20b|héllo 12 1 NetworkError"; got != want {
		t.Errorf("the page got %q, want %q", got, want)
	}
}

// Elements can extend the built-in ones: <button is=...>.
func TestExtendedBuiltins(t *testing.T) {
	got := outOf(t, `
		const log = [], box = document.createElement("div");
		document.body.append(box);
		box.innerHTML = "<a is=my-link title=t></a>";
		class Link extends HTMLAnchorElement {
			static observedAttributes = ["title"];
			constructor() { super(); log.push("new"); }
			connectedCallback() { log.push("in"); }
			disconnectedCallback() { log.push("out"); }
			attributeChangedCallback(name, old, now) { log.push(name + "=" + now); }
		}
		customElements.define("my-link", Link, { extends: "a" });
		log.push(box.firstChild instanceof Link);
		box.innerHTML = "<p><a is=my-link></a><b is=my-link></b></p>";
		log.push(box.querySelector("b") instanceof Link);
		const made = document.createElement("a", { is: "my-link" });
		made.title = "x";
		log.push(new Link().localName, document.createElement("a") instanceof Link);
		try { customElements.define("my-other", class extends HTMLElement {}, { extends: "nope" }); } catch (e) { log.push(e.name); }
		return log.join(" ");`, http.NotFound)
	if want := "new title=t in true out new in false new title=x new a false NotSupportedError"; got != want {
		t.Errorf("the page got %q, want %q", got, want)
	}
}

// Scripts read and set the attributes of elements as properties.
func TestReflectedAttributes(t *testing.T) {
	got := outOf(t, `
		const out = [], box = document.createElement("div");
		document.body.append(box);
		box.innerHTML = "<table><colgroup><col span=0><tr><td colspan=5000 bgcolor=red></table><ol start=x></ol><img loading=LAZY><p id=a></p><p id=b></p><i aria-labelledby='b none a'></i>";
		const q = (s) => box.querySelector(s), i = q("i");
		out.push(q("col").span, q("td").colSpan, q("td").bgColor, q("ol").start, q("img").loading, q("img").decoding);
		out.push(i.ariaLabelledByElements.map((e) => e.id).join(), i.ariaLabelledByElements === i.ariaLabelledByElements);
		i.ariaLabelledByElements = [q("ol")];
		out.push(i.getAttribute("aria-labelledby") === "", i.ariaLabelledByElements[0].localName, i.ariaOwnsElements);
		i.ariaLabelledByElements = null;
		out.push(i.hasAttribute("aria-labelledby"));
		q("td").colSpan = 3; q("td").noWrap = true;
		out.push(q("td").getAttribute("colspan"), q("td").outerHTML.includes("nowrap"));
		out.push(Object.keys(HTMLOListElement.prototype).includes("start"), Object.keys(Element.prototype).includes("getAttribute"));
		return out.join(" ");`, http.NotFound)
	if want := "1 1000 red 1 lazy auto b,a true true ol  false 3 true true true"; got != want {
		t.Errorf("the page got %q, want %q", got, want)
	}
}

// URLPattern matches addresses with patterns.
func TestURLPattern(t *testing.T) {
	got := outOf(t, `
		const p = new URLPattern("/books/:id(\\d+){/:page}?", "https://a.test"), out = [];
		out.push(p.test("https://a.test/books/12"), p.test("https://a.test/books/x"), p.test("https://b.test/books/12"));
		const m = p.exec("https://a.test/books/12/3").pathname;
		out.push(m.groups.id, m.groups.page, p.pathname, p.hostname, p.search, p.hasRegExpGroups);
		try { new URLPattern("/no-base"); } catch (e) { out.push(e.name); }
		return out.join(" ");`, http.NotFound)
	if want := `true false false 12 3 /books/:id(\d+)/:page? a.test * true TypeError`; got != want {
		t.Errorf("the page got %q, want %q", got, want)
	}
}

// Enter in an editable element makes a new line where new lines show, and
// splits the paragraph in one for plain text.
func TestParagraphs(t *testing.T) {
	got := outOf(t, `
		const out = [], box = document.createElement("div");
		document.body.append(box);
		const enter = (html) => {
			box.innerHTML = html;
			const b = box.querySelector("b").firstChild;
			box.firstChild.focus();
			getSelection().collapse(b, 1);
			document.execCommand("insertParagraph");
			out.push(box.firstChild.innerHTML.replace("\n", "|"));
		};
		enter("<span contenteditable style='white-space:pre-line'><b>xy</b></span>");
		enter("<span contenteditable><b>xy</b></span>");
		enter("<span contenteditable><div style='display:inline'><b>xy</b></div></span>");
		enter("<div contenteditable=plaintext-only><p><b>xy</b></p></div>");
		out.push("[" + document.queryCommandValue("bold") + "]");
		return out.join(" ");`, http.NotFound)
	if want := `<b>x|y</b> <b>x<br>y</b> <div style="display:inline"><b>x<br>y</b></div> <p><b>x</b></p><p><b>y</b></p> [true]`; got != want {
		t.Errorf("the page got %q, want %q", got, want)
	}
}

// A script may put in any number of style elements, frames and requests that fail
// in one go: the page doesn't wait for a place among its own tasks.
func TestManyAtOnce(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body><script>
let styles = 0, frames = 0, failed = 0;
for (let i = 0; i < 400; i++) {
  const s = document.createElement("style"); s.textContent = "p { color: red }"; s.onload = () => styles++; document.body.append(s);
  fetch("file:///x").catch(() => failed++);
}
</script>`)
	got := ""
	for end := time.Now().Add(20 * time.Second); got != "400 400" && time.Now().Before(end); time.Sleep(time.Millisecond) {
		p.Tick()
		got = eval(t, p, `styles + " " + failed`)
	}
	if got != "400 400" {
		t.Errorf("%s heard of, not 400 of each", got)
	}
}
