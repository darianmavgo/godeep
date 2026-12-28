package gomiumgio

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// The answers are what Chromium 162 gave without a window on the screen.
func TestOutsideMovesWindow(t *testing.T) {
	a := attachTo(t, "about:blank")
	a.value("", "Target.setDiscoverTargets", `{"discover":true}`)
	a.value("", "Target.setAutoAttach", tabsFirst)
	id, s := a.tab(`{"url":"about:blank"}`)
	var of struct {
		Window int             `json:"windowId"`
		Bounds json.RawMessage `json:"bounds"`
	}
	where := func() string {
		t.Helper()
		if err := json.Unmarshal(a.ask("", "Browser.getWindowForTarget", fmt.Sprintf(`{"targetId":%q}`, id)).Result, &of); err != nil {
			t.Fatal(err)
		}
		return string(of.Bounds)
	}
	const inner = "[innerWidth,innerHeight,outerWidth,outerHeight,screenX,screenY,document.visibilityState].join()"
	at := func(l, t, w, h int, state string) string {
		return fmt.Sprintf(`{"left":%d,"top":%d,"width":%d,"height":%d,"windowState":%q}`, l, t, w, h, state)
	}
	if got, want := where(), at(10, 10, 780, 580, "normal"); got != want {
		t.Fatalf("at first %s, not %s", got, want)
	}
	a.becomes(s, inner, "762,484,780,580,10,10,visible")
	for _, c := range []struct{ method, params, bounds, page string }{
		{"setWindowBounds", `"bounds":{"left":10,"top":20,"width":700,"height":500}`, at(10, 20, 700, 500, "normal"), "682,404,700,500,10,20,visible"},
		{"setWindowBounds", `"bounds":{"width":100,"height":50}`, at(10, 20, 522, 98, "normal"), "504,2,522,98,10,20,visible"},
		{"setContentsSize", `"width":520,"height":300`, at(10, 20, 538, 396, "normal"), "520,300,538,396,10,20,visible"},
		{"setWindowBounds", `"bounds":{"windowState":"maximized"}`, at(0, 0, 800, 600, "maximized"), "782,495,800,600,0,0,visible"},
		{"setWindowBounds", `"bounds":{"left":5}`, at(10, 20, 538, 396, "normal"), "520,300,538,396,10,20,visible"},
		{"setWindowBounds", `"bounds":{"windowState":"minimized"}`, at(10, 20, 538, 396, "minimized"), "520,300,538,396,10,20,hidden"},
		{"setWindowBounds", `"bounds":{"windowState":"normal"}`, at(10, 20, 538, 396, "normal"), "520,300,538,396,10,20,visible"},
		{"setWindowBounds", `"bounds":{"windowState":"fullscreen"}`, at(0, 0, 800, 600, "fullscreen"), "800,600,800,600,0,0,visible"},
		{"setWindowBounds", `"bounds":{"windowState":"normal"}`, at(10, 20, 538, 396, "normal"), "520,300,538,396,10,20,visible"},
	} {
		a.ask("", "Browser."+c.method, fmt.Sprintf(`{"windowId":%d,%s}`, of.Window, c.params))
		if got := where(); got != c.bounds {
			t.Errorf("%s %s: %s, not %s", c.method, c.params, got, c.bounds)
		}
		a.becomes(s, inner, c.page)
	}
	made := a.ask("", "Target.createTarget", `{"url":"about:blank","newWindow":true,"left":30,"top":40,"width":640,"height":480}`)
	id = strings.Trim(part(made.Result, "targetId"), `"`)
	if got, want := where(), at(30, 40, 640, 480, "normal"); got != want {
		t.Errorf("a new window is at %s, not %s", got, want)
	}
}
