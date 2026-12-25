package content

import (
	"context"
	"testing"
	"time"
)

func TestAutofocus(t *testing.T) {
	for name, c := range map[string]struct{ url, body, want string }{
		"field":        {"", `<input id=a><input id=b autofocus><input id=c autofocus>`, "b"},
		"none":         {"", `<input id=a>`, ""},
		"can't":        {"", `<input id=a disabled autofocus><input id=b type=hidden autofocus><input id=c style="display:none" autofocus><textarea id=d autofocus></textarea>`, "d"},
		"script first": {"", `<input id=a><input id=b autofocus><script>document.getElementById("a").focus()</script>`, "a"},
		"part named":   {"#part", `<input id=b autofocus><p id=part>here</p>`, ""},
		"added":        {"", `<div id=x></div><script>document.addEventListener("DOMContentLoaded", () => { document.getElementById("x").innerHTML = "<input id=late autofocus>" })</script>`, "late"},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := LoadHTML(context.Background(), "https://example.com/"+c.url, "<!doctype html><body>"+c.body, nil)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			for end := time.Now().Add(time.Second); got != c.want || got == ""; time.Sleep(10 * time.Millisecond) {
				if n := p.FocusedByScript(); n != nil {
					got = n.Get("id")
				}
				if time.Now().After(end) {
					break
				}
			}
			if got != c.want {
				t.Errorf("%q has the focus, want %q", got, c.want)
			}
		})
	}
}

// What has the focus loses it when it can't have it any more, once the page
// is drawn; the frame has it for the page around it.
func TestFocusLeaves(t *testing.T) {
	p := loadHTML(t, `<button id=a>a</button><button id=b>b</button><iframe id=f srcdoc="<input id=i>"></iframe>`)
	for _, c := range []struct{ do, now, then string }{
		{`a.focus(); a.disabled = true`, "a", ""},
		{`b.focus(); b.style.visibility = "hidden"`, "b", ""},
		{`f.contentDocument.getElementById("i").focus()`, "f", "f"},
	} {
		if got := eval(t, p, c.do+`; document.activeElement.id`); got != c.now {
			t.Errorf("%s: %q at once, want %q", c.do, got, c.now)
		}
		_, _ = p.Runtime.Call("__fireFrames", 0.0)
		if got := eval(t, p, `document.activeElement.id`); got != c.then {
			t.Errorf("%s: %q later, want %q", c.do, got, c.then)
		}
	}
}
