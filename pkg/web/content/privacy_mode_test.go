package content

import (
	"context"
	"strings"
	"testing"

	"godeep/pkg/web/fetch"
)

func TestPrivacyAndMinFontModePrefs(t *testing.T) {
	const docHTML = `<!doctype html><p id=tiny style="font-size:8px">hi</p><p id=zero style="font-size:0">z</p>`

	fOff := fetch.New()
	pOff, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", docHTML, Options{Fetcher: fOff})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pOff.Close() })
	got, err := pOff.EvalConsole(`[navigator.doNotTrack, navigator.globalPrivacyControl, getComputedStyle(tiny).fontSize, getComputedStyle(zero).fontSize].join(",")`)
	if err != nil || strings.Trim(got, `"`) != `,false,8px,0px` {
		t.Fatalf("default mode: got %v (err %v), want \",false,8px,0px\"", got, err)
	}

	fOn := fetch.New()
	fOn.Prefer("preference.enable_do_not_track", "true")
	fOn.Prefer("preference.universal_optout.enabled", "true")
	fOn.Prefer("preference.webkit.webprefs.minimum_font_size", "14")
	pOn, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", docHTML, Options{Fetcher: fOn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pOn.Close() })
	got, err = pOn.EvalConsole(`[navigator.doNotTrack, navigator.globalPrivacyControl, getComputedStyle(tiny).fontSize, getComputedStyle(zero).fontSize].join(",")`)
	if err != nil || strings.Trim(got, `"`) != `1,true,14px,0px` {
		t.Fatalf("enabled mode: got %v (err %v), want \"1,true,14px,0px\"", got, err)
	}
}
