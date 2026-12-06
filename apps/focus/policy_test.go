package focus

import (
	"strings"
	"testing"
	"time"
)

func TestCanonical(t *testing.T) {
	got, err := Canonical("https://WWW.Example.com/a/b?q=1")
	if err != nil || got != "www.example.com" {
		t.Fatalf("url: %q %v", got, err)
	}
	got, err = Canonical("*.Example.com.")
	if err != nil || got != "example.com" {
		t.Fatalf("wildcard: %q %v", got, err)
	}
	got, err = Canonical("example.com:443")
	if err != nil || got != "example.com" {
		t.Fatalf("port: %q %v", got, err)
	}
	got, err = Canonical("1.2.3.4")
	if err != nil || got != "1.2.3.4" {
		t.Fatalf("ip: %q %v", got, err)
	}
	for _, bad := range []string{"localhost", "127.0.0.1", "::1", "com", "", "*", "not a host"} {
		if _, err := Canonical(bad); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
	got, err = Canonical("bücher.de")
	if err != nil || got != "xn--bcher-kva.de" {
		t.Fatalf("idna: %q %v", got, err)
	}
}

func TestBlocksAllowWins(t *testing.T) {
	p := Policy{Active: true, Block: []string{"example.com", "1.2.3.4"}, Allow: []string{"docs.example.com"}}
	if !p.Blocks("www.example.com") || !p.Blocks("example.com") {
		t.Fatal("example.com and its subdomains are blocked")
	}
	if p.Blocks("docs.example.com") || p.Blocks("a.docs.example.com") {
		t.Fatal("the allow list covers docs.example.com and names under it")
	}
	if p.Blocks("example.org") || p.Blocks("1.2.3.5") {
		t.Fatal("other names stay open")
	}
	if !p.Blocks("1.2.3.4") {
		t.Fatal("the address is blocked")
	}
	off := p
	off.Active = false
	if off.Blocks("www.example.com") || !off.Listed("www.example.com") {
		t.Fatal("an inactive block does not refuse, and the list still matches")
	}
	if p.Blocks("localhost") || p.Blocks("127.0.0.1") {
		t.Fatal("localhost stays reachable")
	}
}

func TestParseEnd(t *testing.T) {
	loc := time.FixedZone("EST", -5*3600)
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, loc)
	end, err := ParseEnd("45m", now)
	if err != nil || !end.Equal(now.Add(45*time.Minute)) {
		t.Fatalf("45m: %v %v", end, err)
	}
	end, err = ParseEnd("1d2h", now)
	if err != nil || !end.Equal(now.Add(26*time.Hour)) {
		t.Fatalf("1d2h: %v %v", end, err)
	}
	end, err = ParseEnd("until 17:00", now)
	want := time.Date(2026, 12, 6, 17, 0, 0, 0, loc)
	if err != nil || !end.Equal(want) {
		t.Fatalf("until 17:00: %v %v", end, err)
	}
	end, err = ParseEnd("until 9:00", now)
	want = time.Date(2026, 12, 7, 9, 0, 0, 0, loc)
	if err != nil || !end.Equal(want) {
		t.Fatalf("until tomorrow: %v %v", end, err)
	}
	if _, err := ParseEnd("0s", now); err == nil {
		t.Fatal("zero duration accepted")
	}
	if _, err := ParseEnd("nope", now); err == nil {
		t.Fatal("bad duration accepted")
	}
}

func TestCheckEnd(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	var p Policy
	if err := p.CheckEnd(now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := p.CheckEnd(now, now.Add(30*time.Second)); err == nil {
		t.Fatal("shorter than a minute")
	}
	if err := p.CheckEnd(now, now.Add(MaxBlock+time.Hour)); err == nil {
		t.Fatal("longer than a week")
	}
	p.Active = true
	p.End = now.Add(2 * time.Hour)
	if err := p.CheckEnd(now, now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := p.CheckEnd(now, now.Add(90*time.Minute)); err == nil {
		t.Fatal("a running block was shortened")
	}
}

func TestRewriteHosts(t *testing.T) {
	prev := "127.0.0.1 localhost\r\n::1 localhost\r\n"
	if RewriteHosts(prev, nil) != prev {
		t.Fatal("an untouched hosts file was rewritten")
	}
	p := Policy{Active: true, Block: []string{"example.com"}, Allow: []string{"www.example.com"}}
	names := HostNames(p)
	if strings.Join(names, ",") != "example.com" {
		t.Fatalf("names: %q", names)
	}
	next := RewriteHosts(prev, names)
	if !strings.Contains(next, "127.0.0.1 localhost") || !strings.Contains(next, "\r\n") {
		t.Fatalf("lost the original file:\n%s", next)
	}
	if !strings.Contains(next, "0.0.0.0 example.com") || strings.Contains(next, "www.example.com") {
		t.Fatalf("section:\n%s", next)
	}
	again := RewriteHosts(next, names)
	if again != next {
		t.Fatal("rewriting the same section changed the file")
	}
	cleared := RewriteHosts(next, nil)
	if strings.Contains(cleared, MarkBegin) || !strings.Contains(cleared, "127.0.0.1 localhost") {
		t.Fatalf("clear:\n%s", cleared)
	}
	if got := SectionNames(next); len(got) != 1 || got[0] != "example.com" {
		t.Fatalf("section names: %q", got)
	}
}
