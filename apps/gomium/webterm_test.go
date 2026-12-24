package gomium

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestWebTermBatchAndREPL(t *testing.T) {
	var posted string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			http.SetCookie(w, &http.Cookie{Name: "wt", Value: "yes", Path: "/", MaxAge: 3600})
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><html><head><title>WebTerm Lab</title><style>
				body { margin: 0; font-family: sans-serif; padding: 16px; }
				button, input { display: block; margin: 6px 0; padding: 6px; width: 200px; }
			</style></head><body>
				<h1 id="hdr">Hello WebTerm</h1>
				<a id="next" href="/page2">Page 2</a>
				<button id="boom" type="button">Trigger Error</button>
				<button id="bump" type="button">Bump</button>
				<div id="count">0</div>
				<form method="POST" action="/echo">
					<input id="msg" name="msg" type="text">
					<button id="send" type="submit">Send</button>
				</form>
				<script>
					localStorage.setItem("mode", "devloop");
					console.log("webterm booted");
					let c = 0;
					document.getElementById("bump").addEventListener("click", () => {
						c++;
						document.getElementById("count").textContent = String(c);
					});
					document.getElementById("boom").addEventListener("click", () => {
						throw new Error("intentional test error");
					});
				</script>
			</body></html>`)
		case "/echo":
			b, _ := io.ReadAll(r.Body)
			posted = string(b)
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><title>Echo</title><p id="res">`+posted+`</p>`)
		case "/page2":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><title>Page Two</title><h1>Second</h1>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	vol := memfs.New("GODEEPDATA")
	st := settings.Open(vol)
	shotPath := filepath.Join(t.TempDir(), "wt.png")

	// 1. Batch JSON mode with --cmd, --eval, and --shot.
	opt, err := ParseWebTermArgs([]string{
		"--width", "900", "--height", "600", "--settle", "200ms",
		"--cmd", "click #bump",
		"--eval", `document.getElementById("count").textContent`,
		"--shot", shotPath,
		"--json",
		srv.URL + "/",
	})
	if err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	if err := RunWebTerm(ctx, opt, WebTermEnv{Out: &out, Err: &errBuf, Store: st}); err != nil {
		t.Fatalf("RunWebTerm batch: %v (stderr=%s)", err, errBuf.String())
	}
	var rep WebTermReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal report: %v\nraw:\n%s", err, out.String())
	}
	if rep.Title != "WebTerm Lab" || rep.ConsoleErrors != 0 || rep.NetworkErrors != 0 {
		t.Errorf("unexpected report: %+v", rep)
	}
	if len(rep.Evals) != 1 || !strings.Contains(rep.Evals[0].Result, "1") {
		t.Errorf("evals = %+v", rep.Evals)
	}
	if rep.LocalStorage["mode"] != "devloop" || rep.Cookies["wt"] != "yes" {
		t.Errorf("storage=%v cookies=%v", rep.LocalStorage, rep.Cookies)
	}
	if fi, err := os.Stat(shotPath); err != nil || fi.Size() < 100 {
		t.Errorf("shot %s: %v", shotPath, err)
	}

	// 2. Interactive REPL mode: inspect DOM, click, type, submit POST form, back, console errors.
	script := strings.Join([]string{
		"open " + srv.URL + "/",
		"console",
		"net",
		"dom #hdr",
		"text #hdr",
		"links",
		"forms",
		"rect #hdr",
		":1 + 2",
		"cookies",
		"storage",
		"type #msg hello-omarchy",
		"key enter",
		"text #res",
		"back",
		"click #boom",
		"errors",
		"quit",
	}, "\n") + "\n"

	out.Reset()
	errBuf.Reset()
	replOpt := &WebTermOptions{Width: 900, Height: 600, Scale: 1, Settle: 150 * time.Millisecond}
	if err := RunWebTerm(ctx, replOpt, WebTermEnv{
		In:    strings.NewReader(script),
		Out:   &out,
		Err:   &errBuf,
		Store: st,
	}); err != nil {
		t.Fatalf("RunWebTerm REPL: %v (stderr=%s)", err, errBuf.String())
	}
	got := out.String()
	for _, want := range []string{
		"webterm booted",
		"Hello WebTerm",
		"Page 2 -> " + srv.URL + "/page2",
		"3",
		"wt = yes",
		"mode = devloop",
		"msg=hello-omarchy",
		"intentional test error",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("REPL output missing %q:\n%s", want, got)
		}
	}
	if !strings.Contains(posted, "msg=hello-omarchy") {
		t.Errorf("POST body = %q", posted)
	}

	// 3. --fail-on-error returns non-zero when JS throws.
	failOpt, err := ParseWebTermArgs([]string{"--cmd", "click #boom", "--fail-on-error", srv.URL + "/"})
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := RunWebTerm(ctx, failOpt, WebTermEnv{Out: &out, Err: &errBuf, Store: st}); err == nil {
		t.Error("expected --fail-on-error to fail on uncaught JS error")
	}
}
