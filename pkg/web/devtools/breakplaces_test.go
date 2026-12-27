package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// breakplaces.txt has programs with ¦ where Chromium 162 lets a breakpoint be.
func TestPlacesInCode(t *testing.T) {
	p := newProbe(t, "<p>")
	p.call("Runtime.enable", "")
	p.call("Debugger.enable", "")
	b, err := os.ReadFile("testdata/breakplaces.txt")
	if err != nil {
		t.Fatal(err)
	}
	for want := range strings.Lines(string(b)) {
		want = strings.TrimSpace(want)
		s := strings.ReplaceAll(want, "¦", "")
		q, _ := json.Marshal(s)
		v := p.call("Runtime.compileScript", `{"expression":`+string(q)+`,"sourceURL":"places.js","persistScript":true}`)
		l := p.call("Debugger.getPossibleBreakpoints", fmt.Sprintf(`{"start":{"scriptId":%q,"lineNumber":0,"columnNumber":0}}`, at(v, "scriptId")))
		got, n := "", 0
		all, _ := at(l, "locations").([]any)
		for _, x := range all {
			c := int(at(x, "columnNumber").(float64))
			got += s[n:c] + "¦"
			n = c
		}
		if got += s[n:]; got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

// breaklines.txt has programs, and where Chromium 162 puts a breakpoint that is set on
// each of their lines.
func TestBreakLines(t *testing.T) {
	b, err := os.ReadFile("testdata/breaklines.txt")
	if err != nil {
		t.Fatal(err)
	}
	l := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "====\n")
	for i := 0; i+1 < len(l); i += 2 {
		p := newProbe(t, "<p>")
		p.call("Runtime.enable", "")
		p.call("Debugger.enable", "")
		q, _ := json.Marshal(l[i] + "\n//# sourceURL=t.js")
		p.call("Runtime.evaluate", `{"expression":`+string(q)+`}`)
		for want := range strings.Lines(l[i+1]) {
			var line, column int
			fmt.Sscanf(want, "%d:%d", &line, &column)
			v := p.call("Debugger.setBreakpointByUrl", fmt.Sprintf(`{"url":"t.js","lineNumber":%d,"columnNumber":%d}`, line, column))
			got := fmt.Sprintf("%d:%d -> %v:%v\n", line, column, at(v, "locations.0.lineNumber"), at(v, "locations.0.columnNumber"))
			if got != want {
				t.Errorf("program %d: got %swant %s", i/2, got, want)
			}
			p.call("Debugger.removeBreakpoint", fmt.Sprintf(`{"breakpointId":%q}`, at(v, "breakpointId")))
		}
	}
}
