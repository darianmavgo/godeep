package gomiumgio

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gioui.org/io/transfer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
)

// A script gets what is on the clipboard once the person has allowed it to the
// site, and no more questions after that.
func TestClipboardRead(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><title>clip</title><body><script>
			let said = "";
			const ask = (f) => { said = ""; f().then((s) => { said = "got " + s; }, (e) => { said = e.name + ": " + e.message; }); };
			const item = async () => { const [i] = await navigator.clipboard.read(); return i.types + " " + await (await i.getType("text/plain")).text(); };
		</script>`)
	}))
	defer srv.Close()
	st := settings.Open(memfs.New("GODEEPDATA"))
	r := openWith(t, st, srv.URL)
	tab := r.win.tab()
	until := func(what string, done func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !done(); time.Sleep(2 * time.Millisecond) {
			if r.run(); time.Now().After(end) {
				t.Fatalf("no %s: the page has %s", what, r.eval("said"))
			}
		}
	}
	question := func() {
		t.Helper()
		until("question", func() bool { return tab.asked.shown != nil })
		if k := tab.asked.shown.kinds; len(k) != 1 || k[0] != content.ClipboardRead {
			t.Fatalf("asked for %v", k)
		}
	}
	give := func(text string) {
		t.Helper()
		until("reading", r.router.ClipboardRequested)
		r.router.Queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader(text)) }})
	}
	says := func(want string) {
		t.Helper()
		until("answer", func() bool { return r.eval("said") != "" })
		if got := r.eval("said"); got != want {
			t.Errorf("the page has %q, want %q", got, want)
		}
	}
	const denied = "NotAllowedError: Failed to execute 'readText' on 'Clipboard': Read permission denied."

	r.do(`ask(() => navigator.clipboard.readText())`)
	question()
	if r.router.ClipboardRequested() {
		t.Error("it is read before the person has answered")
	}
	tab.answer("") // closed
	says(denied)
	r.do(`ask(() => navigator.clipboard.readText())`)
	question()
	tab.answer("allow")
	give("a word")
	says("got a word")
	r.do(`ask(item)`)
	give("another")
	says("got text/plain another")
	if tab.asked.shown != nil {
		t.Error("asked again")
	}
	r.do(`ask(() => navigator.clipboard.readText())`) // nothing on it
	says("got ")
	r.do(`ask(async () => (await navigator.permissions.query({ name: "clipboard-read" })).state)`)
	says("got granted")
	r.win.tell(srv.URL, []string{content.ClipboardRead}, "block")
	r.do(`ask(() => navigator.clipboard.readText())`)
	says(denied)
}
