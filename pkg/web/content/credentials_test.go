package content

import (
	"context"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// keeper is accounts with an answer for pages that ask by themselves.
type keeper struct {
	accounts
	asked []string
	kept  []Login
}

func (k *keeper) Login(_ context.Context, origin, mediation string) *Login {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.asked = append(k.asked, origin+" "+mediation)
	if of := k.of[origin]; len(of) > 0 && mediation != "silent" {
		return &of[0]
	}
	return nil
}

func (k *keeper) Keep(origin string, l Login) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.kept = append(k.kept, l)
}

func (k *keeper) SignedOut(origin string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.asked = append(k.asked, origin+" out")
}

func TestPasswordCredentials(t *testing.T) {
	inner := loginServer(t, map[string]string{"/in": `<!doctype html><script>
navigator.credentials.get({ password: true }).then((c) => c && c.password, (e) => e.name).then((r) => parent.postMessage(r, "*"));</script>`})
	srv := loginServer(t, map[string]string{
		"/":      `<!doctype html><form id=f><input name=a autocomplete=username value=dora><input name=b type=password autocomplete="x new-password" value=made-up-3></form>`,
		"/outer": `<!doctype html><script>window.got = ""; onmessage = (e) => { got = String(e.data); };</script><iframe src="` + inner.URL + `/in"></iframe>`,
	})
	k := &keeper{accounts: accounts{of: map[string][]Login{srv.URL: {{"ann", "made-up-1"}}, inner.URL: {{"bob", "made-up-2"}}}}}
	open := func(path string) *Page {
		p, err := LoadWithOptions(t.Context(), srv.URL+path, Options{ViewportWidth: 800, ViewportHeight: 600, Fetcher: fetch.New(), Passwords: k, WallClock: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Close() })
		p.LayoutBox(800, nil)
		return p
	}
	p := open("/")
	for _, c := range [][2]string{
		{`n.get({ password: true }).then((c) => [c.type, c.id, c.password, c.name, c instanceof PasswordCredential, Object.keys(c).length].join())`, "password,ann,made-up-1,,true,0"},
		{`n.get({ password: true, mediation: "silent" })`, "null"},
		{`n.get({ federated: { providers: ["https://a.test"] } })`, "null"},
		{`n.get({ password: true, mediation: "conditional" })`, "NotSupportedError"},
		{`n.create({ password: f }).then((c) => c.id + " " + c.password)`, "dora made-up-3"},
		{`n.create({ password: { id: "a", password: "" } })`, "TypeError"},
		{`n.create({ password: { id: "a", password: "b", iconURL: "x" } })`, "SyntaxError"},
		{`n.create({ federated: { id: "a", provider: "https://a.test/x" } }).then((c) => c.type + " " + c.provider)`, "federated https://a.test"},
		{`n.store(new PasswordCredential(f))`, "undefined"},
		{`n.store(new PasswordCredential({ id: "a", password: "b", iconURL: "http://a.test/i" }))`, "SecurityError"},
		{`n.store({})`, "TypeError"},
		{`n.preventSilentAccess()`, "undefined"},
		{`(async () => { try { return typeof new Credential(); } catch (e) { return e.name; } })()`, "TypeError"},
	} {
		eval(t, p, `var n = navigator.credentials, r = "waits"; Promise.resolve(`+c[0]+`).then((v) => { r = String(v); }, (e) => { r = e.name; }); ""`)
		if !ticked(p, 5*time.Second, func() bool { return eval(t, p, `r`) != "waits" }) || eval(t, p, `r`) != c[1] {
			t.Errorf("%s: %s, want %s", c[0], eval(t, p, `r`), c[1])
		}
	}
	if len(k.kept) != 1 || k.kept[0].Username != "dora" || k.kept[0].Password != "made-up-3" {
		t.Errorf("%d are stored", len(k.kept))
	}
	if len(k.asked) != 3 || k.asked[2] != srv.URL+" out" {
		t.Errorf("asked: %q", k.asked)
	}

	// A frame of another site gets none, not even its own.
	p = open("/outer")
	if !ticked(p, 5*time.Second, func() bool { return eval(t, p, `got`) != "" }) || eval(t, p, `got`) != "NotAllowedError" {
		t.Errorf("the frame has %q", eval(t, p, `got`))
	}
	if len(k.asked) != 3 {
		t.Error("the browser was asked for the frame")
	}
}
