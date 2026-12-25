package gomiumgio

import (
	"image"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestAboutPage(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), HomeURL)
	r.appMenu()
	shot(t, r.win, "aboutmenu", image.Pt(1024, 800))
	r.run()
	r.pick("About Gomium")
	r.run()
	if got := r.win.tab().currentURL(); got != aboutURL {
		t.Fatalf("the menu opens %s", got)
	}
	if got := r.eval("document.title"); got != "Settings - About Gomium" {
		t.Errorf("the title is %q", got)
	}
	if got, want := r.eval("version.textContent"), "Version "+r.value("browser_identity.version")+" "; !strings.HasPrefix(got, want) || want == "Version  " {
		t.Errorf("%q doesn't start with %q", got, want)
	}
	if got := r.eval(`document.querySelector("#side .on").textContent`); got != "About Gomium" {
		t.Errorf("marked in the menu: %q", got)
	}
	shot(t, r.win, "about", image.Pt(1024, 680))
	for _, u := range []string{"chrome://help", "about:help", "chrome://help/"} {
		if got := builtInURL(u); got != aboutURL {
			t.Errorf("%s: %s", u, got)
		}
	}
}
