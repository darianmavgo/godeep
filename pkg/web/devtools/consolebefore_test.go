package devtools

import (
	"encoding/json"
	"runtime"
	"slices"
	"testing"
)

// What a page said before the tools were opened is told with its objects, as V8 keeps
// them, and every message has a time of its own: the console ends groups by those.
func TestConsoleBefore(t *testing.T) {
	p := newProbe(t, `<script>
console.log("text", {a: 1}, [1, 2, 3], new Map([[1, 2]]), function f(a) {}, /x/g);
console.group("g"); console.log("in"); console.groupEnd(); console.log("out");
console.error(new Error("bad"));
setTimeout(() => { null.x }, 0);
</script>`)
	for range 50 {
		p.b.tick()
	}
	runtime.GC()
	runtime.GC()
	p.call("Runtime.enable", "")
	var got []string
	last := 0.0
	for _, m := range p.got {
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		type arg struct {
			Type, Description string
			Value             any
		}
		var e struct {
			Method string
			Params struct {
				Type             string
				Timestamp        float64
				Args             []arg
				ExceptionDetails struct{ Exception arg }
			}
		}
		if err := json.Unmarshal(b, &e); err != nil {
			t.Fatal(err)
		}
		args := e.Params.Args
		switch e.Method {
		case "Runtime.consoleAPICalled":
			got = append(got, e.Params.Type)
		case "Runtime.exceptionThrown":
			got = append(got, "thrown")
			args = []arg{e.Params.ExceptionDetails.Exception}
		default:
			continue
		}
		if e.Params.Timestamp <= last {
			t.Errorf("%s is told at %f, after one at %f", b, e.Params.Timestamp, last)
		}
		last = e.Params.Timestamp
		for _, a := range args {
			s, _ := a.Value.(string)
			if a.Description != "" {
				s = a.Description
			}
			if len(s) > 20 {
				s = s[:20]
			}
			got = append(got, a.Type+" "+s)
		}
	}
	want := []string{"log", "string text", "object Object", "object Array(3)", "object Map(1)", "function function f(a) {}", "object /x/g",
		"startGroup", "string g", "log", "string in", "endGroup", "string console.groupEnd", "log", "string out",
		"error", "object Error: bad\n    at ht", "thrown", "object TypeError: Cannot re"}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// An error from inside the browser's own functions lists none of what they are made of,
// and one that nobody caught comes without a stack from before the tools were there.
func TestConsoleErrors(t *testing.T) {
	p := newProbe(t, `<script>new Response("nope").json().catch((e) => console.error(e));
setTimeout(() => { null.x }, 0);</script>`)
	for range 50 {
		p.b.tick()
	}
	p.call("Runtime.enable", "")
	l := p.events("Runtime.consoleAPICalled")
	if len(l) != 1 || at(l[0], "args.0.description") != `SyntaxError: Unexpected token 'o', "nope" is not valid JSON` {
		t.Error(l)
	}
	if l = p.events("Runtime.exceptionThrown"); len(l) != 1 || at(l[0], "exceptionDetails.lineNumber") != 1.0 || at(l[0], "exceptionDetails.stackTrace") != nil {
		t.Error(l)
	}
}
