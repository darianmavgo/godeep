//go:build !godeep

package main

import (
	"flag"
	"reflect"
	"testing"
	"time"
)

func TestReadsOnly(t *testing.T) {
	for cmd, want := range map[string]bool{
		"uptime": true, "cat /ram/gomium-log.txt": true, "look state": true, "slot": true,
		`settings sql "select count(*) from web_history"`:        true,
		`settings sql "select max(created_ms) from web_cookies"`: true,
		`settings sql "select name, domain from web_cookies"`:    true,
		"selftest TestLoopback":                                  true,
		"reboot":                                                 false, "slot switch latest": false, "rm /ram/x": false, "kill 3": false, "look key super+q": false,
		"cat /ram/x; reboot": false, "cat /Volumes/GODEEPDATA/godeep/godeep.db": false, "cat /ram/x | sh": false, "cat a > b": false, "selftest": false, "selftest TestMic": false, "crash fatal": false, "": false,
		`settings sql -w "delete from web_history"`:                  false,
		`settings sql "delete from web_history"`:                     false,
		`settings sql "select 1; delete from web_history"`:           false,
		`settings sql "select 1" ; reboot "x"`:                       false,
		`settings sql "select value from web_cookies"`:               false,
		`settings sql "select * from web_cookies"`:                   false,
		`settings sql "select * from secrets"`:                       false,
		`settings sql "select name, (select 1) from web_cookie_jar"`: false,
	} {
		if err := readsOnly(cmd); (err == nil) != want {
			t.Errorf("readsOnly(%q) = %v, want allowed: %v", cmd, err, want)
		}
	}
}

func TestState(t *testing.T) {
	const a = "{\n \"BarItems\": [{\"Text\": \"14:31\"}],\n \"Pointer\": {\n  \"X\": 1\n },\n \"Dim\": 0,\n \"Windows\": [\n   \"Title\": \"Gomium\",\n   \"Title\": \"term1 · sh\",\n ]}"
	const b = "{\n \"BarItems\": [{\"Text\": \"14:32\"}],\n \"Pointer\": {\n  \"X\": 1\n },\n \"Dim\": 1,\n \"Windows\": [\n   \"Title\": \"Gomium\",\n   \"Title\": \"term1 · sh\",\n ]}"
	if usedState(a) != usedState(b) {
		t.Error("the bar's clock and the dimmed screen count as use")
	}
	if usedState("{\"Pointer\": {\n  \"X\": 2,\n  \"Y\": 3\n }}") != usedState("{\"Pointer\": {\n  \"X\": 4,\n  \"Y\": 3\n }}") {
		t.Error("a pointer that moves counts as use")
	}
	if got := gomiumLog.FindAllString("bootlog.txt gomium-log.txt\ngomium-log-205146.txt tmp/", -1); len(got) != 2 {
		t.Error("debug logs:", got)
	}
	if !inTerminal(a) || inTerminal(`"Title": "term1 · sh", "Title": "Gomium"`) || inTerminal("{}") {
		t.Error("inTerminal")
	}
}

func TestChanged(t *testing.T) {
	got := changed([]string{"docs/progress.db", "pkg/web/js/x.go", "pkg/web/js/prelude/00_base.js", "pkg/web/js/testdata/a/b.txt", "go.mod", ""})
	if want := []string{"pkg/web/js", "pkg/web/js/prelude"}; !reflect.DeepEqual(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestParse(t *testing.T) {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	d, now := fs.Duration("for", 0, ""), fs.String("now", "", "")
	words, err := parse(fs, []string{"abc", "-for", "15m", "def", "-now", "go for it"})
	if err != nil || !reflect.DeepEqual(words, []string{"abc", "def"}) || *d != 15*time.Minute || *now != "go for it" {
		t.Errorf("%q %v %v %q", words, err, *d, *now)
	}
}

func TestUnusedSince(t *testing.T) {
	at := time.Date(2026, 12, 24, 17, 0, 0, 0, time.UTC)
	s := seen{State: "a", Since: at.Add(-10 * time.Minute), At: at}
	if got := s.since("a", at.Add(15*time.Second)); !got.Equal(s.Since) {
		t.Errorf("the time doesn't go on: %v", got)
	}
	for name, now := range map[string]time.Time{"b": at.Add(time.Second), "a": at.Add(2 * time.Minute)} {
		if got := s.since(name, now); !got.Equal(now) {
			t.Errorf("%s at %v: %v", name, now, got)
		}
	}
	if now := at; !(seen{}).since("a", now).Equal(now) {
		t.Error("counts without a look")
	}
}
