package content

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
)

// Fonts that scripts make and those of style sheets, as document.fonts has
// them. Wide text is drawn with Go Mono, 12 pixels a letter at 20.
func TestFontFace(t *testing.T) {
	asked := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked[r.URL.Path]++
		switch r.URL.Path {
		case "/mono.ttf":
			_, _ = w.Write(gomono.TTF)
		case "/sheet.ttf":
			_, _ = w.Write(goregular.TTF)
		case "/bad.ttf":
			_, _ = io.WriteString(w, "<html>")
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><style>@font-face{font-family:"Of Sheet";src:url(sheet.ttf);font-weight:100 900}</style>
				<body style="font:20px serif"><span id=s>iiiiiiiiii</span><script>
				const s = document.getElementById("s"), wide = (f) => { s.style.fontFamily = f; return Math.round(s.getBoundingClientRect().width); };
				const fail = (p) => p.then(() => "loaded", (e) => e.name);
				const on = (f) => { const c = document.createElement("canvas").getContext("2d"); c.font = "20px " + f; return Math.round(c.measureText("iiiiiiiiii").width); };
				const mono = "data:font/ttf;base64,`+base64.StdEncoding.EncodeToString(gomono.TTF)+`";
				const bytes = Uint8Array.from(atob(mono.split(",")[1]), (c) => c.charCodeAt(0));</script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	for _, c := range []struct{ name, script, want string }{
		{"load, then add", `const f = new FontFace("My Font", "url(/mono.ttf)", { weight: "bold" }); const a = f.status; const p = f.load(); const b = f.status;
			const got = await p; const c = wide("'My Font'") === 120; document.fonts.add(f); return [a, b, f.status, got === f, f.family, f.weight, f.style, c, wide("'My Font'")]`, "unloaded,loading,loaded,true,My Font,bold,normal,false,120"},
		{"add, then used", `const f = new FontFace("F", "url(/mono.ttf)"); document.fonts.add(f); wide("F"); await document.fonts.ready; return [f.status, wide("F")]`, "loaded,120"},
		{"added while it loads", `const f = new FontFace("F", "url(/mono.ttf)"); f.load(); document.fonts.add(f); wide("F"); await f.loaded; return [document.fonts.has(f), wide("F")]`, "true,120"},
		{"bytes", `const f = new FontFace("F", bytes.buffer); document.fonts.add(f); return [f.status, wide("F"), await fail(new FontFace("G", new Uint8Array(9)).loaded)]`, "loaded,120,SyntaxError"},
		{"data address", `const f = await new FontFace("F", "url(" + mono + ")").load(); document.fonts.add(f); return wide("F")`, "120"},
		{"refused", `const f = new FontFace("F", "nonsense"); return [f.status, await fail(f.loaded), await fail(f.load()), await fail(new FontFace("F", "url(/none.ttf)").load()), await fail(new FontFace("F", "url(/bad.ttf)").load())]`, "error,SyntaxError,SyntaxError,NetworkError,NetworkError"},
		{"taken away", `const f = await new FontFace("F", "url(/mono.ttf)").load(); const was = wide("F"); document.fonts.add(f); const w = wide("F"); return [w, document.fonts.delete(f), document.fonts.delete(f), wide("F") === was]`, "120,true,false,true"},
		{"kept when the styles change", `const f = await new FontFace("F", "url(/mono.ttf)").load(); document.fonts.add(f); wide("F"); const st = document.createElement("style"); st.textContent = "@font-face{font-family:X;src:url(x.ttf)} p{color:red}";
			document.head.append(st); wide("F"); st.remove(); document.querySelector("style").textContent += " b{}"; return [wide("F"), document.fonts.has(f)]`, "120,true"},
		{"of a sheet", `const f = [...document.fonts][0]; const before = [document.fonts.size, f.family, f.weight, f.status, document.fonts.check("20px 'Of Sheet'")]; const got = await document.fonts.load("20px 'Of Sheet'", "a");
			let no; try { document.fonts.add(f) } catch (e) { no = e.name } return [...before, got.length, got[0] === f, f.status, document.fonts.check("20px 'Of Sheet'"), no]`, "1,Of Sheet,100 900,unloaded,false,1,true,loaded,true,InvalidModificationError"},
		{"no such font", `return [(await document.fonts.load("20px Nobody")).length, document.fonts.check("20px Nobody"), await fail(document.fonts.load("rubbish"))]`, "0,true,SyntaxError"},
		{"told", `const got = []; document.fonts.addEventListener("loadingdone", (e) => got.push(e.type, e.fontfaces.length, e.fontfaces[0].family)); await new FontFace("F", "url(/mono.ttf)").load(); await 0; return got`, "loadingdone,1,F"},
		{"on a canvas", `const was = on("F"); document.fonts.add(await new FontFace("F", "url(/mono.ttf)").load()); return [was === 120, on("F")]`, "false,120"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := LoadWithOptions(context.Background(), srv.URL, Options{ViewportWidth: 800})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			if err := p.Eval(`(async () => {`+c.script+`})().then((v) => { window.got = String(v) }, (e) => { window.got = "threw " + e })`, "test"); err != nil {
				t.Fatal(err)
			}
			got := ""
			for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
				p.Tick()
				if v, _ := p.EvalConsole(`window.got`); v != "undefined" {
					got = strings.Trim(v, `"`)
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
	if n := asked["/mono.ttf"]; n == 0 {
		t.Error("no font was asked for")
	}
}
