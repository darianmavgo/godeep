package content

import (
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// A page can tell whether a program drives the browser, in its frames too.
func TestWebdriverIsHonest(t *testing.T) {
	for _, automated := range []bool{false, true} {
		f := fetch.New()
		f.Automated = func(time.Time) bool { return automated }
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<iframe srcdoc="<p>x"></iframe>`, Options{Fetcher: f})
		if err != nil {
			t.Fatal(err)
		}
		want := "false false"
		if automated {
			want = "true true"
		}
		if got, err := p.EvalConsole("navigator.webdriver + ' ' + document.querySelector('iframe').contentWindow.navigator.webdriver"); err != nil || got != want && got != `"`+want+`"` {
			t.Errorf("automated %v: %s %v, want %s", automated, got, err, want)
		}
		p.Close()
	}
}
