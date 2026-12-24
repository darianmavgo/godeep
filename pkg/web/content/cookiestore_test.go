package content

import (
	"net/http"
	"net/url"
	"strings"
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
  const two = (c) => JSON.stringify(c, ["name", "value"]);
  log.push(two(await cookieStore.getAll()), document.cookie, two(await cookieStore.get("b")), await cookieStore.get("none"));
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

// All that cookieStore says of cookies, on a page of http://127.0.0.1 in
// Chromium 162. There a change right after onchange is set isn't told yet; here it is.
func TestCookieStoreItems(t *testing.T) {
	p := framed(t, map[string]string{"/": cookieItemsPage}, nil)
	until(t, p, "the page", func() bool { return eval(t, p, `done`) != "" })
	got, want := strings.Split(eval(t, p, `done`), "\n"), strings.Split(strings.TrimSpace(cookieItems), "\n")
	for i := range max(len(got), len(want)) {
		if i >= len(got) || i >= len(want) || got[i] != want[i] {
			t.Fatalf("line %d:\n got %s\nwant %s", i+1, strings.Join(got[min(i, len(got)):], "\n"), strings.Join(want[min(i, len(want)):], "\n"))
		}
	}
}

const cookieItemsPage = `<!doctype html><script>
var done="";const log=[],show=(l)=>JSON.stringify(l,(k,v)=>k==="expires"&&v?Math.round((v-t0)/1e4)*1e4:v);const t0=Date.now();
(async()=>{
 cookieStore.onchange=(e)=>log.push("change "+show(e.changed)+" "+show(e.deleted));
 const w=()=>new Promise(r=>setTimeout(r,5));
 for(const c of ["a=1","b=2; path=/; max-age=60","c=3; samesite=strict","d=4; samesite=none; secure","e=5; domain=127.0.0.1","f=6; samesite=lax; path=/","g; path=/","i=8; samesite=none","j=9; max-age=99999999999"]){document.cookie=c;await w();log.push(c+" => "+show((await cookieStore.getAll()).slice(-1)))}
 log.push(show(await cookieStore.getAll()));
 await cookieStore.set("k","v");await w();
 await cookieStore.set({name:"l",value:"w",expires:t0+50000,sameSite:"lax",partitioned:true});await w();
 await cookieStore.set({name:"m",value:"w",maxAge:30,path:"/"});await w();
 log.push(show(await cookieStore.get("l")),show(await cookieStore.get("k")),show(await cookieStore.get("m")));
 await cookieStore.set("k","v");await w();
 await cookieStore.delete("k");await w();
 await cookieStore.delete({name:"l",partitioned:true});await w();
 document.cookie="a=1; max-age=0";await w();
 await cookieStore.set("k","");await w();
 log.push(show(Object.keys((await cookieStore.getAll())[0])));
 const e=new CookieChangeEvent("x",{changed:[{name:"q",value:1,domain:null,path:"/",expires:t0+2e4,secure:1,sameSite:"lax",partitioned:0,foo:1}],deleted:[{name:"z",expires:null}]});
 log.push(show(e.changed),show(e.deleted),e.changed===e.changed,Object.isFrozen(e.changed));
 for(const f of [()=>new CookieChangeEvent("x",{changed:[{sameSite:"q"}]}),()=>new CookieChangeEvent("x",{changed:[1]}),()=>new CookieChangeEvent("x",{changed:[{expires:"x"}]}),()=>new CookieChangeEvent("x",{changed:1})])try{f();log.push("ok")}catch(x){log.push(x.name+": "+x.message)}
 done=log.join("\n");
})().catch(e=>{done=log.join("\n")+"\nFAILED "+e+e.stack});
</script>`

const cookieItems = `
change [{"domain":null,"expires":null,"name":"a","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"1"}] []
a=1 => [{"domain":null,"expires":null,"name":"a","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"1"}]
change [{"domain":null,"expires":60000,"name":"b","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"2"}] []
b=2; path=/; max-age=60 => [{"domain":null,"expires":60000,"name":"b","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"2"}]
change [{"domain":null,"expires":null,"name":"c","partitioned":false,"path":"/","sameSite":"strict","secure":false,"value":"3"}] []
c=3; samesite=strict => [{"domain":null,"expires":null,"name":"c","partitioned":false,"path":"/","sameSite":"strict","secure":false,"value":"3"}]
change [{"domain":null,"expires":null,"name":"d","partitioned":false,"path":"/","sameSite":"none","secure":true,"value":"4"}] []
d=4; samesite=none; secure => [{"domain":null,"expires":null,"name":"d","partitioned":false,"path":"/","sameSite":"none","secure":true,"value":"4"}]
change [{"domain":null,"expires":null,"name":"e","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"5"}] []
e=5; domain=127.0.0.1 => [{"domain":null,"expires":null,"name":"e","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"5"}]
change [{"domain":null,"expires":null,"name":"f","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"6"}] []
f=6; samesite=lax; path=/ => [{"domain":null,"expires":null,"name":"f","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"6"}]
change [{"domain":null,"expires":null,"name":"","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"g"}] []
g; path=/ => [{"domain":null,"expires":null,"name":"","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"g"}]
i=8; samesite=none => [{"domain":null,"expires":null,"name":"","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"g"}]
change [{"domain":null,"expires":34560000000,"name":"j","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"9"}] []
j=9; max-age=99999999999 => [{"domain":null,"expires":34560000000,"name":"j","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"9"}]
[{"domain":null,"expires":null,"name":"a","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"1"},{"domain":null,"expires":60000,"name":"b","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"2"},{"domain":null,"expires":null,"name":"c","partitioned":false,"path":"/","sameSite":"strict","secure":false,"value":"3"},{"domain":null,"expires":null,"name":"d","partitioned":false,"path":"/","sameSite":"none","secure":true,"value":"4"},{"domain":null,"expires":null,"name":"e","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"5"},{"domain":null,"expires":null,"name":"f","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"6"},{"domain":null,"expires":null,"name":"","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"g"},{"domain":null,"expires":34560000000,"name":"j","partitioned":false,"path":"/","sameSite":"lax","secure":false,"value":"9"}]
change [{"domain":null,"expires":null,"name":"k","partitioned":false,"path":"/","sameSite":"strict","secure":true,"value":"v"}] []
change [{"domain":null,"expires":50000,"name":"l","partitioned":true,"path":"/","sameSite":"lax","secure":true,"value":"w"}] []
change [{"domain":null,"expires":30000,"name":"m","partitioned":false,"path":"/","sameSite":"strict","secure":true,"value":"w"}] []
{"domain":null,"expires":50000,"name":"l","partitioned":true,"path":"/","sameSite":"lax","secure":true,"value":"w"}
{"domain":null,"expires":null,"name":"k","partitioned":false,"path":"/","sameSite":"strict","secure":true,"value":"v"}
{"domain":null,"expires":30000,"name":"m","partitioned":false,"path":"/","sameSite":"strict","secure":true,"value":"w"}
change [] [{"domain":null,"name":"k","partitioned":false,"path":"/","sameSite":"strict","secure":true}]
change [] [{"domain":null,"name":"l","partitioned":true,"path":"/","sameSite":"lax","secure":true}]
change [] [{"domain":null,"name":"a","partitioned":false,"path":"/","secure":false}]
change [{"domain":null,"expires":null,"name":"k","partitioned":false,"path":"/","sameSite":"strict","secure":true,"value":""}] []
["domain","expires","name","partitioned","path","sameSite","secure","value"]
[{"domain":null,"expires":20000,"name":"q","partitioned":false,"path":"/","sameSite":"lax","secure":true,"value":"1"}]
[{"expires":null,"name":"z"}]
true
true
TypeError: Failed to construct 'CookieChangeEvent': Failed to read the 'changed' property from 'CookieChangeEventInit': Failed to read the 'sameSite' property from 'CookieListItem': The provided value 'q' is not a valid enum value of type CookieSameSite.
TypeError: Failed to construct 'CookieChangeEvent': Failed to read the 'changed' property from 'CookieChangeEventInit': The provided value is not of type 'CookieListItem'.
TypeError: Failed to construct 'CookieChangeEvent': Failed to read the 'changed' property from 'CookieChangeEventInit': Failed to read the 'expires' property from 'CookieListItem': The provided double value is non-finite.
TypeError: Failed to construct 'CookieChangeEvent': Failed to read the 'changed' property from 'CookieChangeEventInit': The provided value cannot be converted to a sequence.
`
