package content

import (
	"net/http"
	"net/url"
	"testing"

	"godeep/pkg/web/cookies"
)

func TestCookieStore(t *testing.T) {
	p := framed(t, map[string]string{"/": `<!doctype html><script>
var log = [], told = [];
cookieStore.onchange = (e) => told.push(e.isTrusted + " " + e.changed.map((c) => c.name + "=" + c.value) + "-" + e.deleted.map((c) => c.name + c.value));
const no = async (what, p) => { try { await p; log.push(what + " kept"); } catch (e) { log.push(e.name); } };
(async () => {
  await cookieStore.set("a", 'x "y"');
  document.cookie = "b=2";
  document.cookie = "b=2";
  await cookieStore.set({ name: "old", value: "1", expires: Date.now() - 1000 });
  log.push(JSON.stringify(await cookieStore.getAll()), document.cookie, JSON.stringify(await cookieStore.get("b")), await cookieStore.get("none"));
  await cookieStore.delete("a");
  log.push(document.cookie);
  await no("empty", cookieStore.get());
  await no("prefix", cookieStore.set("__Http-a", "1"));
  await no("path", cookieStore.set({ name: "a", value: "1", path: "x" }));
  await no("domain", cookieStore.set({ name: "a", value: "1", domain: "example.org" }));
  await no("control", cookieStore.set("a\r", "1\r2"));
  history.pushState(null, "", "/elsewhere");
  log.push(document.cookie);
})();
</script>`}, nil)
	const want = `[{"name":"a","value":"x \"y\""},{"name":"b","value":"2"}] a=x "y"; b=2 {"name":"b","value":"2"}  b=2 TypeError TypeError TypeError TypeError TypeError b=2`
	until(t, p, "the cookies", func() bool { return eval(t, p, `String(log.length)`) == "11" })
	if got := eval(t, p, `log.join(" ")`); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	until(t, p, "the events", func() bool { return eval(t, p, `told.join("|")`) == `true a=x "y"-|true b=2-|true -aundefined` })
	// Another tab's page, or an answer, tells it too.
	u, _ := url.Parse(p.URL)
	p.fetcher.Cookies.SetCookies(u, cookies.FromHeader(http.Header{"Set-Cookie": {"c=3; Path=/", "h=4; HttpOnly; Path=/"}}))
	until(t, p, "the answer's cookie", func() bool { return eval(t, p, `told.slice(3).join("|")`) == "true c=3-" })
}
