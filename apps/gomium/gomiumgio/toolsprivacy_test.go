package gomiumgio

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"godeep/apps/gomium"
	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/fetch"
)

// privacySite is a page over https that asks another site for much, and http for more.
func privacySite(t *testing.T) *webSite {
	s := newWebSite(t)
	s.page("app.test/", `<!doctype html><title>One</title><link rel=icon href="data:,">
<img src="https://two.test/set?n=first"><img src="https://sub.app.test/set?n=near">
<img src="http://plain.test/picture"><script src="http://plain.test/script"></script>
<link rel=stylesheet href="http://plain.test/sheet"><iframe src="http://plain.test/frame"></iframe>
<iframe src="https://two.test/frame"></iframe><iframe src="/ruled"></iframe>
<script>
var bench = () => 0, say = [];
document.cookie = "script=1; Secure"; document.cookie = "wrong=1; Domain=two.test"; document.cookie = "__Host-bad=1; Secure; Path=/x";
onload = async () => {
	for (const u of ["https://two.test/set?n=second", "https://two.test/open?n=cors", "/set?n=own", "http://plain.test/fetch"])
		await fetch(u, {credentials: "include", mode: u.includes("open") ? "cors" : "no-cors"}).catch(() => 0);
	try { new EventSource("http://plain.test/events").onerror = () => say.push("no events"); } catch (e) { say.push(e.name + e.message); }
	const x = new XMLHttpRequest(); x.onerror = () => { say.push("no xhr"); setTimeout(() => document.title = "all", 300); }; x.open("PUT", "http://plain.test/xhr"); x.send("body");
};
</script>`,
		"Set-Cookie", "first=1; Secure; HttpOnly", "Set-Cookie", "strict=1; SameSite=Strict", "Set-Cookie", "old=1; Max-Age=0", "Set-Cookie", "elsewhere=1; Domain=two.test")
	s.page("two.test/frame", `<!doctype html><title>Two</title><script>document.cookie = "inframe=1; Secure; SameSite=None"; document.cookie = "laxframe=1"; fetch("/set?n=inside");</script>`)
	s.page("app.test/ruled", `<!doctype html><title>Ruled</title><img src="https://two.test/ruled-picture"><script src="https://two.test/ruled-script"></script>
<link rel=stylesheet href="https://two.test/ruled-sheet"><iframe src="https://two.test/ruled-frame"></iframe>
<style>@font-face { font-family: far; src: url(https://two.test/ruled-font); } p { font-family: far; background: url(https://two.test/ruled-background); }</style><p>text</p>
<script>
fetch("https://two.test/ruled-fetch").catch(() => 0); navigator.sendBeacon("https://two.test/ruled-beacon", "x"); try { new WebSocket("wss://two.test/ruled-socket"); } catch {} new EventSource("https://two.test/ruled-events");
const v = document.createElement("video"); v.src = "https://two.test/ruled-video"; document.body.append(v);
</script>`, "Content-Security-Policy", "default-src 'self' 'unsafe-inline'")
	s.at("plain.test/picture", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" width="5" height="5"/>`)
	})
	set := func(w http.ResponseWriter, r *http.Request) {
		for _, c := range []string{"none=1; SameSite=None; Secure", "insecure=1; SameSite=None", "lax=1; SameSite=Lax", "unsaid=1", "strict=1; SameSite=Strict",
			"apart=1; SameSite=None; Secure; Partitioned; Path=/", "apartwrong=1; SameSite=None; Partitioned", "__Secure-a=1", "__Host-b=1; Secure; Path=/; SameSite=None", "=; Secure", "big=" + strings.Repeat("x", 4100)} {
			w.Header().Add("Set-Cookie", c)
		}
		w.Header().Set("Content-Type", "text/plain")
		if o := r.Header.Get("Origin"); r.URL.Path == "/open" && o != "" {
			w.Header().Set("Access-Control-Allow-Origin", o)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}
		_, _ = io.WriteString(w, "set")
	}
	for _, at := range []string{"app.test/set", "two.test/set", "two.test/open", "sub.app.test/set"} {
		s.at(at, set)
	}
	return s
}

const privacyScript = `const main = use.main(), out = [];
use.now = "title " + main.inspectedURL();
await use.until("all", async () => await use.inPage("document.title") === "all");
use.now = "reload"; await use.reload(); await use.until("all", async () => await use.inPage("document.title") === "all"); await use.calm();
const cookies = (l) => l.map((c) => (c.cookie?.name() ?? c.cookieLine?.slice(0, 20)) + ":" + c.blockedReasons.join("+")).sort().join(" ");
use.now = "panel"; await use.panel();
const all = use.Logs.NetworkLog.NetworkLog.instance().requests();
out.push("--- requests");
for (const r of all.toSorted((a, b) => a.url() < b.url() ? -1 : a.url() > b.url() ? 1 : 0)) {
	out.push(r.url());
	out.push("  " + [r.resourceType().name(), r.statusCode, r.localizedFailDescription, r.blockedReason(), r.corsErrorStatus()?.corsError, r.mixedContentType, r.securityState(), r.isSameSite(), r.referrerPolicy()].join(","));
	out.push("  sent " + r.includedRequestCookies().map((c) => c.cookie.name() + (c.exemptionReason ? "!" + c.exemptionReason : "") + (c.cookie.partitioned() ? "*" : "")).sort().join(" "), "  not sent " + cookies(r.blockedRequestCookies()));
	out.push("  got " + (r.responseCookies ?? []).map((c) => c.name() + (c.partitioned() ? "*" : "")).sort().join(" "), "  refused " + cookies(r.blockedResponseCookies()));
	// Gomium asks for the files of a frame's style after its load event, and at the end of the file its parser is one column on.
	const by = /ruled-(font|background|events)/.test(r.url()) ? null : r.initiator();
	if (r.blockedReason()) out.push("  " + [r.requestMethod, r.priority(), by?.type, by?.url, by?.lineNumber, by?.columnNumber, (by?.stack?.callFrames ?? []).map((c) => c.functionName + ":" + c.lineNumber + ":" + c.columnNumber).join("/"), r.failed, r.canceled, r.finished, r.requestFormData && await r.requestFormData()].join(","), "  " + r.requestHeaders().map((h) => h.name + ": " + h.value).filter((h) => !/^(user-agent|sec-ch-ua)/i.test(h)).sort().join("; "));
	const d = r.securityDetails();
	if (d) out.push("  " + [d.protocol, d.keyExchange, d.keyExchangeGroup, d.cipher, d.mac, d.subjectName, d.sanList.join("/"), d.issuer.replace(/\d+/g, ""), d.validTo > d.validFrom, d.certificateTransparencyCompliance, d.serverSignatureAlgorithm, d.encryptedClientHello].join(","));
}
use.now = "issues";
out.push("--- the page", "  " + await use.inPage("say.sort().join('\\n  ')"));
const issues = (await use.at("models/issues_manager/issues_manager.js")).IssuesManager.IssuesManager.instance();
out.push("--- issues", ...[...new Set([...issues.issues()].map((i) => { const d = i.details?.() ?? {}; return "  " + i.code() + " " + i.getKind() + " " + [d.insecureURL, d.resolutionStatus, d.resourceType, d.cookie?.name, d.operation, (d.cookieWarningReasons ?? []).join("+"), (d.cookieExclusionReasons ?? []).join("+"), d.operation === "ReadCookie" ? "" : d.cookieUrl, d.operation === "ReadCookie" ? "" : d.siteForCookies].filter(Boolean).join(" "); }))].sort());
use.now = "kept";
out.push("--- cookies kept", ...(await main.networkAgent().invoke_getCookies({urls: ["https://app.test/", "https://two.test/", "https://sub.app.test/"]})).cookies.map((c) => "  " + [c.domain, c.name, c.path, c.secure, c.httpOnly, c.sameSite, c.session, c.partitionKey ? JSON.stringify(c.partitionKey) : ""].join(" ")).sort());
const view = (await use.panel()).networkLogView, settings = use.Common.Settings.Settings.instance();
for (const n of ["network-show-blocked-cookies-only-setting", "network-only-blocked-requests", "network-only-third-party-setting"]) {
	settings.createSetting(n, false).set(true);
	await use.sleep(300);
	out.push("--- " + n, ...view.flatNodesList().filter((x) => x.request?.() && !use.hidden(x)).map((x) => "  " + x.request().url()).sort());
	settings.createSetting(n, false).set(false);
}
for (const f of ["cookie-name:lax", "cookie-domain:two.test", "set-cookie-name:none", "has-overrides:no", "mixed-content:all", "mixed-content:displayed", "scheme:http", "is:service-worker-initiated", "domain:*.test"]) {
	view.setTextFilterValue(f);
	await use.sleep(100);
	out.push(f + ": " + view.flatNodesList().filter((x) => x.request?.() && !use.hidden(x)).length);
}
view.setTextFilterValue("");
return use.lines(out);`

// TestNetworkPrivacy compares what the developer tools say of cookies, mixed content and
// certificates with Chromium 162, for sites with names of their own on this computer.
func TestNetworkPrivacy(t *testing.T) {
	run := func(b networkBrowser) string {
		b.inTools("(async () => { " + networkUse + "; return 1 })()")
		got := b.inTools("Promise.race([use.sleep(60000).then(() => 'TOO LONG ' + use.now), (async () => { try { " + privacyScript + " } catch (e) { return 'FAILED ' + e + e.stack } })()])")
		var text string
		if json.Unmarshal([]byte(got), &text) != nil {
			return got
		}
		return regexp.MustCompile(`(?m) +$`).ReplaceAllString(strings.TrimSpace(text)+"\n", "")
	}
	const file = "testdata/toolsnetwork/privacy.txt"
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		s := privacySite(t)
		leaf, err := s.secure.TLS.GetCertificate(&tls.ClientHelloInfo{ServerName: "app.test"})
		if err != nil {
			t.Fatal(err)
		}
		made, err := x509.ParseCertificate(leaf.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		key := sha256.Sum256(made.RawSubjectPublicKeyInfo)
		c := openChromiumToolsWith(t, chromium, "https://app.test/", []string{
			fmt.Sprintf("--host-resolver-rules=MAP *:443 %s, MAP *:80 %s", s.secure.Listener.Addr(), s.plain.Listener.Addr()),
			"--ignore-certificate-errors-spki-list=" + base64.StdEncoding.EncodeToString(key[:])})
		c.open()
		if err := os.WriteFile(file, []byte(run(c)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	s := privacySite(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), "https://app.test/", func(o *Options) {
		m, err := gomium.ModeHere(t.Context(), o.Store, "")
		if err != nil {
			t.Fatal(err)
		}
		o.Fetcher = &fetch.Fetcher{TLS: &tls.Config{RootCAs: s.roots}, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			switch _, port, _ := net.SplitHostPort(address); port {
			case "443":
				return new(net.Dialer).DialContext(ctx, network, s.secure.Listener.Addr().String())
			case "80":
				return new(net.Dialer).DialContext(ctx, network, s.plain.Listener.Addr().String())
			}
			return nil, errors.New("tests stay on this computer: " + address)
		}}
		o.Fetcher.SetMode(m)
	})
	g := &gomiumTools{t: t, r: r}
	g.open()
	got, w := run(g), strings.ReplaceAll(string(want), "\r", "")
	if to := os.Getenv("PRIVACY_OUT"); to != "" {
		_ = os.WriteFile(to, []byte(got), 0o644)
	}
	if got != w {
		t.Errorf("--- got\n%s\n--- in Chromium\n%s", without(got, w), without(w, got))
	}
}
