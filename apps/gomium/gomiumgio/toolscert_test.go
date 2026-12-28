package gomiumgio

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"image"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/io/key"
	"gioui.org/layout"

	"godeep/apps/gomium"
	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/fetch"
)

const certPanel = `(async () => {
	await use.UI.ViewManager.ViewManager.instance().showView("security");
	const [b] = await use.until("the button", () => { const l = use.all("devtools-button").filter((b) => /certificate/i.test(b.textContent)); return l.length && l; });
	b.click();
	return b.textContent.trim();
})()`

// The button of the Privacy and security panel shows the site's certificate, as Chromium's
// certificate viewer does.
func TestToolsCertificate(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", `<!doctype html><title>One</title><link rel=icon href="data:,"><script>var keys = 0; onkeydown = () => keys++;</script><p>text`)
	s.page("app.test/two", `<!doctype html><title>Two</title><link rel=icon href="data:,"><p>two`)
	s.page("two.test/", `<!doctype html><title>Elsewhere</title><link rel=icon href="data:,"><p>else`)
	saved := filepath.Join(t.TempDir(), "saved.crt")
	asked := make(chan string, 1)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), "https://app.test/", func(o *Options) {
		m, err := gomium.ModeHere(t.Context(), o.Store, "")
		if err != nil {
			t.Fatal(err)
		}
		o.Fetcher = &fetch.Fetcher{TLS: &tls.Config{RootCAs: s.roots}, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			if _, port, _ := net.SplitHostPort(address); port == "443" {
				return new(net.Dialer).DialContext(ctx, network, s.secure.Listener.Addr().String())
			}
			return nil, errors.New("tests stay on this computer: " + address)
		}}
		o.Fetcher.SetMode(m)
		o.WriteFile = writeTo
		o.SaveAs = func(_ context.Context, path string) (string, error) { asked <- path; return saved, nil }
	})
	g := &gomiumTools{t: t, r: r}
	g.open()
	g.inTools("(async () => { " + networkUse + "; return 1 })()")
	var over func() *Tab = g.page
	box := func() *Tab {
		if l := over().certs; len(l) > 0 {
			return l[0].tab
		}
		return nil
	}
	show := func() {
		t.Helper()
		t.Log(g.inTools(certPanel))
		g.until("the viewer", func() bool { return box() != nil && box().web.page != nil && box().web.cacheValid })
	}
	gone := func() { t.Helper(); g.until("its end", func() bool { return box() == nil }) }

	show()
	if got := g.in(box, `document.querySelector("#issued-cn").textContent + "|" + document.querySelector("#sha256").textContent.length + "|" + document.querySelectorAll("div[slot=tab]").length`); got != `"*.test|64|2"` && !strings.Contains(got, "|64|2") {
		t.Errorf("the page has %s", got)
	}
	shot(t, r.win, "certificate", image.Pt(1264, 892))
	// The fields come with the second tab, and the value of the one that is chosen.
	got := g.in(box, `(async () => {
		document.querySelector("#details-tab").click();
		const wait = async (fn) => { for (let i = 0; i < 200; i++) { const v = fn(); if (v) return v; await new Promise((r) => setTimeout(r, 20)); } return "never"; };
		const tree = document.querySelector("#cert-fields"), labels = (of = tree) => of.items.flatMap((i) => [i, ...labels(i)]);
		await wait(() => labels().length > 5);
		const item = labels().find((i) => i.label === "Version");
		tree.selectedItem = item;
		return labels().map((i) => i.label).join(",") + "|" + document.querySelector("#cert-field-value").textContent;
	})()`)
	if !strings.Contains(got, "Serial Number,Certificate Signature Algorithm,Issuer,Validity,Not Before,Not After,Subject,Subject Public Key Info") || !strings.Contains(got, "|Version 3") {
		t.Errorf("the fields are %s", got)
	}
	shot(t, r.win, "certificate2", image.Pt(1264, 892))
	// Export asks where, and writes it.
	g.in(box, `(document.querySelector("#export").click(), 1)`)
	name := ""
	g.until("the question", func() bool {
		select {
		case name = <-asked:
			return true
		default:
			return false
		}
	})
	if !strings.HasSuffix(name, ".crt") {
		t.Errorf("the file is called %q", name)
	}
	g.until("the file", func() bool { b, _ := os.ReadFile(saved); p, _ := pem.Decode(b); return p != nil })

	// The page below hears nothing meanwhile, and Escape ends it.
	r.press("X", 0)
	g.frame()
	if n := g.inPage("keys"); n != "0" {
		t.Errorf("the page got %s keys", n)
	}
	r.press(key.NameEscape, 0)
	gone()

	// So does its button.
	show()
	b := g.page().certs[0].tab
	r.click(float32(b.viewX+b.viewSize.X-20), float32(b.viewY-24))
	gone()

	// It stays for another page of the site, and goes with the site.
	show()
	g.page().navigate("https://app.test/two", true)
	g.until("the page", func() bool { p := g.page().web.page; return p != nil && p.Title == "Two" })
	g.frame()
	if box() == nil {
		t.Error("it has gone with a page of the same site")
	}
	g.page().navigate("https://two.test/", true)
	gone()

	// Tools with a window of their own have it there.
	var out *ToolsWindow
	r.win.opt.OpenTools = func(w *ToolsWindow) { out = w }
	g.page().tools.tell(func(layout.Context) { g.page().tools.dock(false) })
	g.until("their window", func() bool { return out != nil })
	theirs := newRig(image.Pt(1000, 700))
	g.each = func() { theirs.frame(0, out.Frame) }
	over = g.tools
	show()
	theirs.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	gone()
	g.each = nil
}
