package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// The load of a page comes after those of its frames, and that of a frame
// without an address as it is put in. A form can be sent into a frame, and a
// frame has the encoding of the page around it if it names none.
func TestFrameLoads(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<meta charset=shift_jis><p id=o></p><script>
				const say = (s) => document.getElementById("o").textContent += s + "|";
				const f = document.createElement("iframe");
				f.name = "f"; f.onload = () => say("empty");
				document.body.append(f);
				say("put in");
				document.write('<form target=f action=/form><input name=q></form>');
				onload = () => {
					say("load " + kid.contentDocument.body.textContent + " " + kid.contentDocument.characterSet);
					document.querySelector("input").value = "\u65e5";
					document.forms[0].submit();
					f.onload = () => say(f.contentWindow.location.search);
				};
			</script><iframe id=kid src=/slow onload='say("frame")'></iframe>`))
		case "/slow":
			time.Sleep(200 * time.Millisecond)
			_, _ = w.Write([]byte("<body>\x93\xfa"))
		default:
			_, _ = w.Write([]byte("<!doctype html>"))
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(context.Background(), srv.URL+"/", Options{Fetcher: fetch.New(), Settle: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got, want := p.Doc.ByID("o").TextContent(), "empty|put in|frame|load 日 Shift_JIS|?q=%93%FA|"; got != want {
		t.Errorf("%s\nwant %s\n%v", got, want, p.JSErrors)
	}
}
