package gofar

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// openHTML writes files into a directory and opens the first one.
func openHTML(t *testing.T, files map[string]string, page string) *Document {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := Open(context.Background(), filepath.Join(dir, page), os.ReadFile, nil)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestScriptsChangeThePage(t *testing.T) {
	doc := openHTML(t, map[string]string{
		"app.js": `document.getElementById("from-file").textContent = "loaded " + location.pathname.split("/").pop();`,
		"page.html": `<!doctype html><title>Before</title><body>
			<p id="greet">static</p>
			<ul id="list"></ul>
			<p id="from-file"></p>
			<div class="ad">advert</div>
			<script>
				document.title = "After";
				document.querySelector("#greet").innerHTML = "Hello from <b>JavaScript</b>";
				var ul = document.getElementById("list");
				["one", "two", "three"].forEach(function (s, i) {
					var li = document.createElement("li");
					li.textContent = s.toUpperCase() + " " + (i + 1);
					ul.appendChild(li);
				});
				document.querySelectorAll("div.ad").forEach(function (d) { d.style.display = "none"; });
				document.write("<p id=written>written " + [1, 2, 3].map(function (x) { return x * 2; }).join(",") + "</p>");
				console.log("ran", ul.children.length);
				setTimeout(function () { document.body.insertAdjacentHTML("beforeend", "<p>later</p>"); }, 50);
				document.addEventListener("DOMContentLoaded", function () { document.getElementById("greet").classList.add("ready"); });
			</script>
			<script src="app.js"></script>
		</body>`,
	}, "page.html")
	if doc.Scripts == nil || doc.Scripts.Ran != 2 || len(doc.Scripts.Errors) != 0 {
		t.Fatalf("scripts: %+v", doc.Scripts)
	}
	text := doc.Blocks.Text()
	for _, want := range []string{"Hello from JavaScript", "ONE 1", "THREE 3", "written 2,4,6", "loaded page.html", "later"} {
		if !strings.Contains(text, want) {
			t.Errorf("page lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "advert") || strings.Contains(text, "static") {
		t.Errorf("page still shows what scripts removed:\n%s", text)
	}
	if doc.Title != "After" {
		t.Errorf("title %q", doc.Title)
	}
	if len(doc.Scripts.Console) != 1 || doc.Scripts.Console[0] != "ran 3" {
		t.Errorf("console %q", doc.Scripts.Console)
	}
	// The order: the write lands where the script was, before app.js's <p>.
	if i, j := strings.Index(text, "written"), strings.Index(text, "later"); i < 0 || j < i {
		t.Errorf("order wrong:\n%s", text)
	}
}

func TestScriptErrorsAndBudget(t *testing.T) {
	start := time.Now()
	doc := openHTML(t, map[string]string{
		"page.html": `<body><p id=a>kept</p>
			<script>null.boom();</script>
			<script>document.getElementById("a").textContent = "second script ran";</script>
			<script src="missing.js"></script>
			<script type="module">import x from "./x.js";</script>
			<script type="application/ld+json">{"not": "js"}</script>
			<script>setInterval(function () { document.body.appendChild(document.createElement("i")); }, 10);</script>
			<script>while (true) {}</script>
			<script>document.body.textContent = "never";</script>
		</body>`,
	}, "page.html")
	if took := time.Since(start); took > ScriptBudget+2*time.Second {
		t.Errorf("a runaway script held the page %v", took)
	}
	log := doc.Scripts
	if log == nil || len(log.Errors) != 3 {
		t.Fatalf("errors: %+v", log)
	}
	for i, want := range []string{"TypeError", "missing.js", "out of time"} {
		if !strings.Contains(log.Errors[i], want) {
			t.Errorf("error %d = %q, want %q in it", i, log.Errors[i], want)
		}
	}
	if text := doc.Blocks.Text(); !strings.Contains(text, "second script ran") || strings.Contains(text, "never") {
		t.Errorf("page:\n%s", text)
	}
}

func TestSelectors(t *testing.T) {
	doc := openHTML(t, map[string]string{
		"page.html": `<body><div id=box class="a b"><p class=x>1</p><section><p class=x data-k="v">2</p></section></div><p class=x>3</p>
			<script>
				var out = [];
				out.push(document.querySelectorAll("#box p.x").length);
				out.push(document.querySelectorAll("div > p").length);
				out.push(document.querySelectorAll(".a.b, section").length);
				out.push(document.querySelector("[data-k=v]").dataset.k);
				out.push(document.querySelector("p.x:first-child").textContent);
				out.push(document.getElementsByClassName("x").length);
				out.push(document.querySelector("section p").closest("#box").id);
				out.push(atob(btoa("h\u00e9llo")) === "h\u00e9llo" ? btoa("hi") : "atob broken");
				try { btoa("\u20ac"); out.push("no throw"); } catch (e) { out.push(e.name); }
				document.body.appendChild(document.createTextNode(out.join("|")));
			</script></body>`,
	}, "page.html")
	if text := doc.Blocks.Text(); !strings.Contains(text, "2|1|2|v|1|3|box|aGk=|TypeError") {
		t.Errorf("got %s", text)
	}
}
