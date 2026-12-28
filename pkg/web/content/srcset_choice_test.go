package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// As Blink's html_srcset_parser.cc reads it.
func TestParseSrcset(t *testing.T) {
	for in, want := range map[string][]candidate{
		"a":                     {{src: "a", density: 1}},
		"a, b 2x":               {{src: "a", density: 1}, {src: "b", density: 2}},
		"a,":                    {{src: "a", density: 1}},
		"a 1x,b 1.5x":           {{src: "a", density: 1}, {src: "b", density: 1.5}},
		"data:,a 1x":            {{src: "data:,a", density: 1}},
		"a 100w 50h, b 200w":    {{src: "a", density: 1, width: 100}, {src: "b", density: 1, width: 200}},
		"a 50h":                 nil,
		"a 0w, b 1x 2x, c -1x":  nil,
		"a +1x, b 1.x, c .5x":   {{src: "c", density: .5}},
		"a (1x, 2x), b":         {{src: "b", density: 1}},
		"a 1e2x":                {{src: "a", density: 100}},
		"a 1w 1x, b 1q, c 1.5w": nil,
		" ,, a":                 {{src: "a", density: 1}},
	} {
		if got := parseSrcset(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %+v, want %+v", in, got, want)
		}
	}
}

func TestPickPicture(t *testing.T) {
	all := parseSrcset("a 1x, b 2x, c 3x")
	here := func(what string) func(string) bool { return func(src string) bool { return src == what } }
	for _, c := range []struct {
		ratio float64
		here  string
		want  string
	}{{1, "", "a"}, {1.1, "", "b"}, {2, "", "b"}, {4, "", "c"}, {1, "c", "c"}, {2, "a", "b"}} {
		if got := pick(all, 0, c.ratio, here(c.here)).src; got != c.want {
			t.Errorf("at %v with %q: %q, want %q", c.ratio, c.here, got, c.want)
		}
	}
}

// Pictures choose again when a script changes them or the sources beside them.
func TestPicturesChooseAgain(t *testing.T) {
	const one = "data:image/svg+xml,<svg%20xmlns='http://www.w3.org/2000/svg'%20width='1'%20height='1'/>"
	const two = "data:image/svg+xml,<svg%20xmlns='http://www.w3.org/2000/svg'%20width='2'%20height='2'/>"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<!DOCTYPE html><body><script></script>")
	}))
	defer srv.Close()
	runCases(t, srv.URL, []scriptCase{{"changes", `async()=>{
		const one="` + one + `", two="` + two + `", out=[];
		const came=(i)=>new Promise(r=>{i.onload=()=>r("load"+i.naturalWidth);i.onerror=()=>r("error"+i.naturalWidth)});
		const i=new Image();
		i.src=one; out.push(await came(i));
		i.src=one; i.src=two; out.push(await came(i));
		const p=document.createElement("picture"), s=document.createElement("source");
		s.srcset=one; p.append(s); p.append(i); out.push(await came(i));
		s.media="print"; out.push(await came(i));
		s.media=""; out.push(await came(i));
		s.remove(); out.push(await came(i));
		i.src=""; out.push(await came(i), i.complete, i.currentSrc);
		i.src=one; await i.decode(); out.push(i.naturalWidth);
		i.src="data:,x"; out.push(await i.decode().catch(e=>e.name));
		return out.join();
	}`, "load1,load2,load1,load2,load1,load2,error0,true,,1,EncodingError"}})
}

// TestSrcsetFaults: the texts are those of Chromium's html_srcset_parser.cc.
func TestSrcsetFaults(t *testing.T) {
	const failed = "Failed parsing 'srcset' attribute value since "
	for in, want := range map[string]string{
		"a 1x, b 2x, c": "",
		"a no, b 1x":    "it has an unknown descriptor.",
		"a 1w 2w":       "it has multiple 'w' descriptors or a mix of 'x' and 'w' descriptors.",
		"a 1x 2h":       "it has multiple 'h' descriptors or a mix of 'x' and 'h' descriptors.",
		"a 1w 2x":       "it has multiple 'x' descriptors or a mix of 'x' and 'w'/'h' descriptors.",
		"a 0w":          "its 'w' descriptor is invalid.",
		"a 1.5h":        "its 'h' descriptor is invalid.",
		"a -1x":         "its 'x' descriptor is invalid.",
		"a 3h":          "it has an 'h' descriptor and no 'w' descriptor.",
	} {
		var said []string
		srcsetOf(in, func(text string) { said = append(said, text) })
		var expect []string
		if want != "" {
			expect = []string{failed + want, `Dropped srcset candidate "a"`}
		}
		if !reflect.DeepEqual(said, expect) {
			t.Errorf("%s: %q, want %q", in, said, expect)
		}
	}
	if got := quoted(`x?a=1&b="<`); got != `"x?a=1&b=\"\u003C"` {
		t.Error(got)
	}
}
