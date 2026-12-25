package main

import (
	"strings"
	"testing"
	"time"
)

func TestScriptPage(t *testing.T) {
	src := []byte("// META: title=A name\n// META: script=/common/a.js\r\n// META: script=b.js\ntest(() => {});\n")
	got := scriptPage("external/wpt/url/x.any.js", src)
	at := 0
	for _, part := range []string{"<title>A name</title>", `src="/resources/testharness.js"`, `src="/resources/testharnessreport.js"`, `src="/common/a.js"`, `src="b.js"`, `src="x.any.js"`} {
		i := strings.Index(got[at:], part)
		if i < 0 {
			t.Fatalf("no %s after byte %d of %s", part, at, got)
		}
		at += i
	}
}

func TestForWindow(t *testing.T) {
	for src, want := range map[string]bool{
		"test()":                                        true,
		"// META: global=window,worker\n":               true,
		"// META: global=worker\n":                      false,
		"// META: global=dedicatedworker,shadowrealm\n": false,
	} {
		if got := forWindow([]byte(src)); got != want {
			t.Errorf("%q: %v", src, got)
		}
	}
}

func TestNeedsMore(t *testing.T) {
	for src, want := range map[string]bool{
		`<script src="/resources/testharness.js"></script>`: false,
		`<img src="https://example.com/a.png">`:             true,
		`<script src=//example.com/a.js></script>`:          true,
		`if (window.testRunner) testRunner.dumpAsText()`:    true,
		`fetch("resources/x.py")`:                           true,
		`location = "http://{{host}}/"`:                     true,
		`xmlns="http://www.w3.org/1999/xhtml"`:              false,
	} {
		if got := needsMore.MatchString(src); got != want {
			t.Errorf("%s: %v", src, got)
		}
	}
}

func TestCause(t *testing.T) {
	for in, want := range map[string]string{
		`FAIL assert_equals: expected "a \"b\"" but got 'c'`: "FAIL assert_equals: expected … but got …",
		"FAIL x should be 1.5. Was 20.\nat line 3":           "FAIL x should be …. Was ….",
		strings.Repeat("é", 100):                             strings.Repeat("é", 70),
	} {
		if got := cause(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestWriteBlink(t *testing.T) {
	got := writeBlink([]tested{
		{name: "blink/fast/css/a.html", same: 1, passed: 3, failed: []gap{{"x", "PASS", "FAIL 1"}, {"y", "PASS", "FAIL 2"}}},
		{name: "css/css-grid/b.html", same: 0, passed: 1, failed: []gap{{"z", "PASS", "FAIL 3"}}},
		{name: "dom/c.html", same: 2, passed: 2},
	}, nil)
	for _, want := range []string{"1 of      3  blink/fast/css\n", "0 of      1  css/css-grid\n", "2 of      2  dom\n", "2 files, 3 tests: FAIL …\n", "1 of 3  blink/fast/css/a.html"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "dom/c.html") {
		t.Error("a file without failures is listed")
	}
}

func TestHistoryText(t *testing.T) {
	when := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	got := historyText([]count{{When: when, Commit: "abc", Suite: "boxes", What: "10 pages", Same: 1, Asked: 4}})
	if !strings.Contains(got, "25.00") || !strings.Contains(got, "10 pages") || strings.Count(got, "\n") != 2 {
		t.Error(got)
	}
}

func TestAreas(t *testing.T) {
	u := usage{"prop align-items": 40, "prop order": 12, "name order": 30, "name scrollIntoView": 25, "prop zoom": 3}
	for in, want := range map[string]int{"align-items: center": 40, "property 'order'": 12, "order": 0, "e.scrollIntoView()": 25, "align-items-valid": 40, "A.prototype.b": 0, "scrollIntoView": 25} {
		if _, got := touches(in, u); got != want {
			t.Errorf("%s: %d, want %d", in, got, want)
		}
	}
	got := areas([]tested{
		{name: "css/css-grid/a.html", failed: []gap{{"x", "PASS", "FAIL"}}},
		{name: "css/css-flexbox/b.html", failed: []gap{{"x", "PASS", "FAIL"}, {"align-items", "PASS", "FAIL"}}},
		{name: "dom/c.html"},
	}, u)
	if len(got) != 2 || got[0].name != "css/css-flexbox" || got[0].tests != 2 || got[0].what != "align-items" {
		t.Errorf("%+v", got)
	}
}
