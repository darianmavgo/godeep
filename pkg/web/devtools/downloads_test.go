package devtools

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// noTabs is a browser without tabs: what is asked of it waits in the channel.
type noTabs struct{ do chan func() }

func (h noTabs) Do(fn func())                                    { h.do <- fn }
func (h noTabs) NewProfile() (*Profile, error)                   { return nil, errors.New("none") }
func (h noTabs) EndProfile(*Profile)                             {}
func (h noTabs) Open(*Profile, TabWish) (*content.Window, error) { return nil, errors.New("none") }
func (h noTabs) Tab(*content.Window) Target                      { return nil }

// A client of the whole browser hears of the files of all tabs, only while it wants to, and
// what it said of where they go ends with it.
func TestBrowserDownloads(t *testing.T) {
	h, bus := noTabs{make(chan func(), 100)}, content.NewBroadcastBus()
	b := NewBrowser(h, &Profile{Windows: content.NewWindows(func() {}), Bus: bus, Fetcher: &fetch.Fetcher{}})
	var got []string
	s := b.NewSession(func(m []byte) { got = append(got, string(m)) })
	run := func() {
		for len(h.do) > 0 {
			(<-h.do)()
		}
	}
	ask := func(method, params string) string {
		t.Helper()
		got = nil
		s.Receive([]byte(`{"id":1,"method":"` + method + `","params":` + params + `}`))
		run()
		if len(got) != 1 {
			t.Fatalf("%s: %q", method, got)
		}
		return got[0]
	}
	run()
	if m := ask("Browser.setDownloadBehavior", `{"behavior":"allow"}`); !strings.Contains(m, "downloadPath not provided") || !strings.Contains(m, "-32602") {
		t.Error(m)
	}
	if m := ask("Browser.setDownloadBehavior", `{"behavior":"allow","downloadPath":"x","browserContextId":"y"}`); !strings.Contains(m, "Failed to find browser context for id y") {
		t.Error(m)
	}
	all, canceled := bus.Downloads(), 0
	begin := func() *content.DownloadTold {
		return all.Begin(content.Download{Tab: "1", Frame: "2", URL: "http://a.test/b", Name: "b", Total: 5}, func() { canceled++ })
	}
	ask("Browser.setDownloadBehavior", `{"behavior":"deny"}`)
	if got = nil; all.Way().How != "deny" {
		t.Errorf("files go %+v", all.Way())
	}
	if begin().Ends("", 0); len(got) != 0 {
		t.Errorf("without eventsEnabled: %q", got)
	}
	ask("Browser.setDownloadBehavior", `{"behavior":"allowAndName","downloadPath":"x","eventsEnabled":true}`)
	if way := all.Way(); way != (content.DownloadWay{How: "allowAndName", Folder: "x"}) {
		t.Errorf("files go %+v", way)
	}
	got = nil
	one := begin()
	one.Got(2) // too soon after the last
	time.Sleep(510 * time.Millisecond)
	one.Got(3)
	one.Ends("x/b", 5)
	one.Ends("", 5)
	id, _ := json.Marshal(one.ID())
	want := []string{
		`{"method":"Browser.downloadWillBegin","params":{"frameId":"2","guid":` + string(id) + `,"suggestedFilename":"b","url":"http://a.test/b"}}`,
		`{"method":"Browser.downloadProgress","params":{"guid":` + string(id) + `,"receivedBytes":0,"state":"inProgress","totalBytes":5}}`,
		`{"method":"Browser.downloadProgress","params":{"guid":` + string(id) + `,"receivedBytes":3,"state":"inProgress","totalBytes":5}}`,
		`{"method":"Browser.downloadProgress","params":{"filePath":"x/b","guid":` + string(id) + `,"receivedBytes":5,"state":"completed","totalBytes":5}}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("it heard\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if ask("Browser.cancelDownload", `{"guid":`+string(id)+`}`); canceled != 0 {
		t.Error("one that is over was canceled")
	}
	two := begin()
	id, _ = json.Marshal(two.ID())
	if ask("Browser.cancelDownload", `{"guid":`+string(id)+`}`); canceled != 1 {
		t.Error("it wasn't canceled")
	}
	if m := ask("Browser.cancelDownload", `{"guid":"none"}`); !strings.Contains(m, "No download item found for the given GUID") {
		t.Error(m)
	}
	s.Close()
	if run(); all.Way().How != "" {
		t.Errorf("once it is gone files go %+v", all.Way())
	}
	got = nil
	if two.Ends("", 0); len(got) != 0 {
		t.Errorf("it still hears: %q", got)
	}
}
