package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestRecordedView has what a recording says of <meta name="viewport"> and of the width of a
// page on a telephone, by which Performance and Lighthouse judge it. The answers are those of
// Chromium 162, which DEVTOOLS_CHROMIUM asks again.
func TestRecordedView(t *testing.T) {
	pages := map[string]string{"/empty": "<!doctype html><title>empty</title>"}
	list := []struct{ page, want string }{
		{`<meta name=viewport content="width=device-width, initial-scale=1"><p>fits</p>`, "width=device-width, initial-scale=1; true"},
		{`<p>says nothing</p>`, "false"},
		{`<meta name=viewport content="width=device-width"><div style="width:900px;height:10px;background:red"></div><p>too wide</p>`, "width=device-width; true"},
		{`<meta name=viewport content="initial-scale=1"><div style="width:900px;height:10px;background:red"></div><p>only a scale</p>`, "initial-scale=1; true"},
		{`<meta name=viewport content="width=device-width, initial-scale=0.5"><p>small</p>`, "width=device-width, initial-scale=0.5; false"},
		{`<meta name=viewport content="width=900"><p>a width of its own</p>`, "width=900; false"},
		{`<meta name=viewport content="width=900, minimum-scale=1, maximum-scale=1"><p>one scale</p>`, "width=900, minimum-scale=1, maximum-scale=1; true"},
	}
	for i, x := range list {
		pages[fmt.Sprintf("/%d", i)] = "<!doctype html><title>x</title>" + x.page
	}
	at := site(t, pages)
	var b asker
	settle := func() []string { return nil }
	if path := os.Getenv("DEVTOOLS_CHROMIUM"); path != "" {
		c := newChromium(t, path, at+"/empty")
		b, settle = c, func() []string { time.Sleep(time.Second); return c.run("1") }
	} else {
		o := newOwn(t, at+"/empty")
		b, settle = o, func() []string {
			for range 10 {
				o.settle(10 * time.Millisecond)
				o.b.show()
			}
			return o.take()
		}
	}
	b.do("Page.enable", "{}")
	for _, phone := range []bool{true, false} {
		if phone {
			b.do("Emulation.setDeviceMetricsOverride", `{"width":400,"height":700,"deviceScaleFactor":2,"mobile":true}`)
		} else {
			b.do("Emulation.clearDeviceMetricsOverride", `{}`)
		}
		for i, x := range list {
			b.do("Tracing.start", `{"transferMode":"ReportEvents","categories":"-*,disabled-by-default-devtools.timeline"}`)
			b.do("Page.navigate", fmt.Sprintf(`{"url":"%s/%d"}`, at, i))
			settle()
			l := append(b.do("Tracing.end", "{}"), settle()...)
			said, fits := "", ""
			for _, m := range l {
				var v struct {
					Params struct {
						Value []struct {
							Name string
							Args struct {
								Data struct {
									Content string
								}
								Frame string
								Fits  *bool `json:"is_mobile_optimized"`
							}
						}
					}
				}
				if err := json.Unmarshal([]byte(m), &v); err != nil {
					continue // whose args are of other kinds
				}
				for _, e := range v.Params.Value {
					switch e.Name {
					case "ParseMetaViewport":
						said += e.Args.Data.Content + "; "
					case "BeginCommitCompositorFrame":
						if fits = fmt.Sprint(*e.Args.Fits); e.Args.Frame == "" {
							t.Error("without its frame")
						}
					}
				}
			}
			want := x.want
			if !phone {
				want = strings.Replace(want, "false", "true", 1)
			}
			if got := said + fits; got != want {
				t.Errorf("telephone %v, %s:\n%s\nnot %s", phone, x.page, got, want)
			}
		}
	}
}
