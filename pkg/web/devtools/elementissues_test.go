package devtools

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestElementIssues: pictures that load late without a size, and what can be used inside
// of a summary, make the issues that Chromium 162 has for them.
func TestElementIssues(t *testing.T) {
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewGray(image.Rect(0, 0, 30, 20))); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".png") && r.URL.Path != "/none.png" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(file.Bytes())
			return
		}
		if r.URL.Path != "/" && r.URL.Path != "/frame" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/frame" {
			_, _ = io.WriteString(w, `<!doctype html><title>Frame</title><img id=framed loading=lazy src=/f.png><details open><summary><button id=framebutton>b</button></summary></details>`)
			return
		}
		_, _ = io.WriteString(w, `<!doctype html><title>Elements</title><style>#px { width: 30px; height: 20px } #half { width: 30px } #calc { width: calc(10px + 5%); height: 2em }
#shape { width: 30px; aspect-ratio: 3 / 2 } #autoshape { width: 30px; aspect-ratio: auto 3 / 2 } #onlyshape { aspect-ratio: 3 / 2 } #content { width: min-content; height: 20px } #flat { width: 30px; height: 0 }
#padded { width: 0; height: 20px; padding: 5px }</style>
<img id=bare loading=lazy src=/bare.png><img id=attrs loading=lazy src=/attrs.png width=30 height=20><img id=onlywidth loading=lazy src=/onlywidth.png width=30>
<img id=px loading=lazy src=/px.png><img id=half loading=lazy src=/half.png><img id=calc loading=lazy src=/calc.png><img id=shape loading=lazy src=/shape.png>
<img id=autoshape loading=lazy src=/autoshape.png><img id=onlyshape loading=lazy src=/onlyshape.png><img id=content loading=lazy src=/content.png><img id=flat loading=lazy src=/flat.png>
<img id=padded loading=lazy src=/padded.png><img id=eager src=/a.png><img id=hidden loading=lazy src=/hidden.png style="display:none"><img id=nosource loading=lazy>
<img id=missing loading=LAZY src=/none.png><img id=missingalt loading=lazy src=/none.png alt=there><img id=set loading=lazy srcset="/b.png 1x"><picture><source srcset=/c.png><img id=inpicture loading=lazy src=/inpicture.png></picture>
<div style="display:none"><img id=inhidden loading=lazy src=/inhidden.png></div><div style="height:9000px"></div><img id=far loading=lazy src=/far.png>
<details open><summary id=s1><button id=button>b</button><a id=nolink>a</a><a id=link href=#>a</a><input id=input><input id=hiddeninput type=hidden><label id=label>l</label>
<select id=select></select><textarea id=textarea></textarea><b id=tab tabindex=-1>t</b><b id=edit contenteditable>e</b><b id=plain contenteditable=plaintext-only>e</b><b id=noedit contenteditable=false>e</b>
<img id=map usemap=#m><video id=video></video><video id=controls controls></video><audio id=audio controls></audio><b><i><button id=deep tabindex=0>d</button></i></b>
<svg id=svg tabindex=0 width=5 height=5><a id=svglink href=#></a></svg><object id=object></object><h2 id=heading>h</h2></summary><button id=outside>b</button></details>
<summary id=alone><button id=inalone>b</button></summary><details><summary id=closed><iframe id=iframe srcdoc=x></iframe><embed id=embed></summary></details>
<div id=to></div><iframe src=/frame></iframe>
<script>async function ask() {
	const wait = () => new Promise((f) => setTimeout(f, 400));
	await wait();
	to.innerHTML = "<details open><summary id=late><button id=whole>b</button></summary></details><img id=lateimage loading=lazy src=/late.png>";
	await wait();
	late.append(Object.assign(document.createElement("button"), {id: "added"}));
	late.insertAdjacentHTML("beforeend", "<b id=inert><button id=inside>b</button></b>");
	document.getElementById("heading").tabIndex = 0;
	document.getElementById("nolink").href = "#later";
	document.getElementById("eager").loading = "lazy";
	document.getElementById("px").style.height = "auto";
	await wait();
}</script>`)
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	issuesLike(t, "elementissues.txt", s.URL+"/", "ask()", "", strings.NewReplacer(s.URL, "SITE"))
}
