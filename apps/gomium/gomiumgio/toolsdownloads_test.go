package gomiumgio

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/devtools"
)

// A client of the developer tools hears of the files that a tab saves, says where they go,
// and cancels them.
func TestToolsDownloads(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch q.URL.Path {
		case "/file":
			w.Header().Set("Content-Disposition", "attachment; filename=hello.txt")
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "Hello world")
		case "/slow":
			w.Header().Set("Content-Disposition", "attachment; filename=slow.txt")
			fmt.Fprint(w, "one")
			w.(http.Flusher).Flush()
			<-q.Context().Done()
		case "/frame":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<a id=a href=/plain download=frame.text>a</a>`)
		case "/plain":
			fmt.Fprint(w, "Hello world")
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><title>T</title><iframe src=/frame></iframe>`)
		}
	}))
	defer srv.Close()
	usual, other := t.TempDir(), filepath.Join(t.TempDir(), "other")
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/", func(o *Options) {
		o.CreateDownload = onDisk(usual)
		o.DownloadTo = func(ctx context.Context, folder, name string) (DownloadFile, error) {
			if err := os.MkdirAll(folder, 0o755); err != nil {
				return nil, err
			}
			return onDisk(folder)(ctx, name)
		}
	})
	t.Cleanup(r.win.Closed)
	w := r.win.tab()
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	type message struct {
		ID     int
		Method string
		Params struct {
			FrameID, GUID, URL, SuggestedFilename, State, FilePath string
			TotalBytes, ReceivedBytes                              int
		}
		Error *struct{ Message string }
	}
	got := make(chan message, 1000)
	s := devtools.NewSession(w.tools, func(b []byte) {
		var m message
		if err := json.Unmarshal(b, &m); err != nil {
			t.Error(err)
		}
		if m.ID != 0 || strings.Contains(m.Method, "download") {
			got <- m
		}
	})
	defer s.Close()
	next := func() message {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			select {
			case m := <-got:
				return m
			default:
				r.run()
			}
		}
		t.Fatal("no message")
		return message{}
	}
	id := 0
	ask := func(method, params string) string {
		t.Helper()
		id++
		s.Receive(fmt.Appendf(nil, `{"id":%d,"method":%q,"params":%s}`, id, method, params))
		for {
			if m := next(); m.ID == id {
				if m.Error != nil {
					return m.Error.Message
				}
				return ""
			}
		}
	}
	// file goes for one with js, and says what Page or Browser tells of it.
	file := func(js string) (first, last message) {
		t.Helper()
		go s.Receive(fmt.Appendf(nil, `{"id":0,"method":"Runtime.evaluate","params":{"expression":%q,"userGesture":true}}`, js))
		first = next()
		for !strings.HasSuffix(first.Method, "downloadWillBegin") {
			first = next()
		}
		if last = next(); last.Params.State != "inProgress" {
			t.Errorf("%s: after the first: %+v", js, last)
		}
		for last.Params.State == "inProgress" {
			last = next()
		}
		if last.Params.GUID != first.Params.GUID {
			t.Errorf("%s: %s and %s", js, first.Params.GUID, last.Params.GUID)
		}
		return first, last
	}
	const inFrame = `frames[0].document.getElementById("a").click()`
	ask("Page.enable", `{}`)
	first, last := file(`location.href = "/file"`)
	if p := first.Params; first.Method != "Page.downloadWillBegin" || p.FrameID != w.seat.ID() || p.SuggestedFilename != "hello.txt" || p.URL != srv.URL+"/file" {
		t.Errorf("first %+v", first)
	}
	if p := last.Params; p.State != "completed" || p.TotalBytes != 11 || p.ReceivedBytes != 11 || p.FilePath != "" {
		t.Errorf("last %+v", last)
	}
	if _, err := os.Stat(filepath.Join(usual, "hello.txt")); err != nil {
		t.Error(err)
	}
	if first, last = file(inFrame); first.Params.FrameID == w.seat.ID() || first.Params.SuggestedFilename != "frame.text" || last.Params.State != "completed" {
		t.Errorf("from the frame: %+v, %+v", first, last)
	}

	for _, how := range []string{"allow", "allowAndName"} {
		if got := ask("Browser.setDownloadBehavior", `{"behavior":"`+how+`"}`); got != "downloadPath not provided" {
			t.Errorf("%s without a folder: %q", how, got)
		}
	}
	ask("Page.disable", `{}`)
	folder, _ := json.Marshal(other)
	ask("Browser.setDownloadBehavior", `{"behavior":"allow","downloadPath":`+string(folder)+`,"eventsEnabled":true}`)
	if first, last = file(inFrame); first.Method != "Browser.downloadWillBegin" || last.Params.FilePath != filepath.Join(other, "frame.text") {
		t.Errorf("to another folder: %+v, %+v", first, last)
	}
	ask("Browser.setDownloadBehavior", `{"behavior":"allowAndName","downloadPath":`+string(folder)+`,"eventsEnabled":true}`)
	if first, last = file(`location.href = "/file"`); last.Params.FilePath != filepath.Join(other, first.Params.GUID) || first.Params.SuggestedFilename != "hello.txt" {
		t.Errorf("by the ID: %+v, %+v", first, last)
	}
	if b, err := os.ReadFile(last.Params.FilePath); string(b) != "Hello world" {
		t.Errorf("the file has %q, %v", b, err)
	}
	ask("Browser.setDownloadBehavior", `{"behavior":"deny","eventsEnabled":true}`)
	if first, last = file(`location.href = "/file"`); last.Params.State != "canceled" || last.Params.TotalBytes != 11 {
		t.Errorf("denied: %+v, %+v", first, last)
	}

	ask("Browser.setDownloadBehavior", `{"behavior":"default","eventsEnabled":true}`)
	s.Receive([]byte(`{"id":0,"method":"Runtime.evaluate","params":{"expression":"location.href = '/slow'","userGesture":true}}`))
	for first = next(); !strings.HasSuffix(first.Method, "downloadWillBegin"); first = next() {
	}
	s.Receive(fmt.Appendf(nil, `{"id":0,"method":"Browser.cancelDownload","params":{"guid":%q}}`, first.Params.GUID))
	for last = next(); last.Params.State != "canceled"; last = next() {
	}
	if got := ask("Browser.cancelDownload", `{"guid":"`+first.Params.GUID+`"}`); got != "" {
		t.Errorf("canceled again: %s", got)
	}
	if got := ask("Browser.cancelDownload", `{"guid":"none"}`); got != "No download item found for the given GUID" {
		t.Errorf("one that isn't there: %q", got)
	}
	ask("Browser.setDownloadBehavior", `{"behavior":"allow","downloadPath":`+string(folder)+`}`)
	s.Close()
	for end := time.Now().Add(10 * time.Second); r.win.profile.shared.Downloads().Way().How != ""; r.run() {
		if time.Now().After(end) {
			t.Fatal("after the client is gone files still go where it wanted them")
		}
	}
}
