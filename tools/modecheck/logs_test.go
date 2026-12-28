package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/debuglog"
)

func ev(ms float64, what, where string, facts ...string) debuglog.Event {
	e := event(0, what, where, facts...).Event
	e.MS = ms
	return e
}

func lines(ds []difference) string {
	var b strings.Builder
	for _, d := range ds {
		b.WriteString(strings.Join([]string{ranks[d.rank][:4], d.what, d.where, d.chrome, d.ours}, "|") + "\n")
	}
	return b.String()
}

func TestCompare(t *testing.T) {
	v := ev(0, debuglog.Version, "x")
	a, b := ev(1, debuglog.Request, "GET /a", "header accept", "*/*"), ev(2, debuglog.Request, "GET /b", "header accept", "*/*")
	c := ev(3, debuglog.Script, "/c")
	if got := compare([][]debuglog.Event{{v, a, b, c}, {v, b, a, c}}, []debuglog.Event{v, b, a, c}); len(got) != 0 {
		t.Errorf("the same: %s", lines(got))
	}
	// What two runs of Chrome don't agree on is chance; the rest isn't.
	b2 := ev(2, debuglog.Request, "GET /b", "header dnt", "1", "whole address", "x")
	got := lines(compare([][]debuglog.Event{{v, a, b, c}, {v, a, a, b, c}}, []debuglog.Event{v, b2, a}))
	for _, want := range []string{
		"What|script|/c|once|never\n",
		"How |request, header accept|GET /b|*/*|(none)\n",
		"How |request, header dnt|GET /b|(none)|1\n",
		"How |order of the requests|request GET /",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "whole") || strings.Count(got, "\n") != 4 {
		t.Error(got)
	}
	var w strings.Builder
	tell(&w, "page", compare([][]debuglog.Event{{v, a, b, c}}, []debuglog.Event{v, a, b}))
	if !strings.Contains(w.String(), "They part first after 3 ms: script /c") {
		t.Error(w.String())
	}
}

func TestCookiesWithoutNames(t *testing.T) {
	sent := func(name string) debuglog.Event {
		return ev(1, debuglog.CookieSend, name+"; GET /", "result", "sent")
	}
	if got := compare([][]debuglog.Event{{sent(unnamed), sent(unnamed)}}, []debuglog.Event{sent("a"), sent("b")}); len(got) != 0 {
		t.Error(lines(got))
	}
	refused := func(name, why string) debuglog.Event {
		return ev(1, debuglog.Cookie, name+"; h", "result", "refused", "why", why)
	}
	kept := ev(1, debuglog.Cookie, "k; h", "result", "kept")
	if got := compare([][]debuglog.Event{{kept, refused(unnamed, "P"), refused(unnamed, "Q")}}, []debuglog.Event{refused("q", "Q"), kept, refused("p", "P")}); len(got) != 0 {
		t.Error(lines(got))
	}
}

func TestFromFirst(t *testing.T) {
	got := fromFirst([]debuglog.Event{ev(0, debuglog.Version, "x"), ev(10, debuglog.Load, "y"), ev(12, debuglog.Console, "z")})
	if got[1].MS != 0 || got[2].MS != 2 {
		t.Errorf("%+v", got)
	}
}

func TestReadConsole(t *testing.T) {
	const log = "[1:2:1224/090000.500:INFO:CONSOLE:1] \"two\nlines\", source: http://localhost/ (1)\r\n" +
		"[1:2:1224/090000.600:ERROR:other.cc:2] no\n" +
		"[1:2:1224/090001.000:INFO:CONSOLE:9] \"last\", source: http://localhost/ (4)\n" +
		"[1:2:1224/090001.000:INFO:CONSOLE:9] \"own\", source: chrome://newtab/ (4)\n"
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	got, err := readConsole(strings.NewReader(log), float64(now.Add(-time.Hour).UnixMilli()), now)
	if err != nil || len(got) != 2 || got[0].Where != "two lines" || got[0].at != 500 || got[1].at != 1000 {
		t.Errorf("%v %+v", err, got)
	}
}

func TestPack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x")
	want := bytes.Repeat([]byte("log "), 1000)
	if err := os.WriteFile(path, want, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pack(path); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path + ".gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(z); err != nil || !bytes.Equal(got, want) {
		t.Error(err, len(got))
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the file is still there")
	}
}

func TestVersion(t *testing.T) {
	const version, want = "162.0.8227.0", "Chromium 162.0.8227.0"
	if versionOK("Google Chrome "+version, want, false) == nil || versionOK("Chromium 163.0.1.2", want, false) == nil || versionOK("Google Chrome 160.0.1.2", want, true) != nil || versionOK(want, want, false) != nil {
		t.Error("another version is taken, or the right one isn't")
	}
}

func TestAtTheEnd(t *testing.T) {
	s := func(where, of string) debuglog.Event { return ev(1, debuglog.Storage, where, "of", of) }
	got := atTheEnd([]debuglog.Event{s("local set a", "x"), s("local set a", "x"), s("local set b", "x"), s("local remove b", "x"),
		s("local set a", "y"), s("local clear ", "y"), ev(2, debuglog.Load, "load"), s("session set a", "x")})
	if want := []debuglog.Event{s("local set a", "x"), ev(2, debuglog.Load, "load"), s("session set a", "x")}; !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
}

func TestStoredText(t *testing.T) {
	for in, want := range map[string]string{"": "", "\x01k\xe9": "ké", "\x00h\x00\xe9\x00": "hé"} {
		if got := fromLocal([]byte(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := hostOf("https://a.test/^0https://b.test"); got != "a.test" {
		t.Error(got)
	}
}

// The time of day in a message is no difference, nor is a message that Chromium
// keeps out of its log.
func TestSaid(t *testing.T) {
	c := ev(1, debuglog.Console, "1:07:54 AM [ERROR] no chunk 5")
	g := ev(1, debuglog.Console, "1:07:53 AM [ERROR] no chunk 5")
	ws := ev(2, debuglog.Console, "WebSocket connection to 'wss://x/' failed: y")
	if got := compare([][]debuglog.Event{{c}}, []debuglog.Event{g, ws}); len(got) != 0 {
		t.Error(lines(got))
	}
	if got := compare([][]debuglog.Event{{c}}, []debuglog.Event{ev(1, debuglog.Console, "1:07:54 AM [ERROR] no chunk 6")}); len(got) == 0 {
		t.Error("another message is no difference")
	}
}
