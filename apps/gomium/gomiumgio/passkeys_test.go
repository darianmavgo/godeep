package gomiumgio

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestGomiumPasskeyOverlayAndPasswordManager(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><body><script>
		window.__state = "init";
		window.createPasskey = () => {
			window.__state = "creating";
			navigator.credentials.create({
				publicKey: {
					challenge: new Uint8Array([1,2,3,4]),
					rp: { name: "Test Site" },
					user: { id: new Uint8Array([7,7,7]), name: "darian@godeep.test", displayName: "Darian" },
					pubKeyCredParams: [{ type: "public-key", alg: -7 }],
					authenticatorSelection: { residentKey: "required", userVerification: "required" }
				}
			}).then(c => { window.__createdID = c.id; window.__state = "created"; })
			  .catch(e => { window.__state = "err:" + e.name + ":" + e.message; });
		};
		window.getPasskey = () => {
			window.__state = "getting";
			navigator.credentials.get({
				publicKey: { challenge: new Uint8Array([5,6,7,8]), userVerification: "required" }
			}).then(c => { window.__gotID = c.id; window.__state = "got"; })
			  .catch(e => { window.__state = "err:" + e.name + ":" + e.message; });
		};
		</script></body></html>`))
	}))
	defer srv.Close()

	st := settings.Open(memfs.New("GODEEPDATA"))
	localURL := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	r := openWith(t, st, localURL)
	tab := r.win.tab()
	step := func(n int) {
		for range n {
			r.frame(30*time.Millisecond, r.win.Frame)
			tab.takeBack(-1)
			if p := tab.WebPage(); p != nil {
				p.Tick()
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	step(4)

	// Start passkey creation -> modal prompt appears.
	if _, err := tab.WebPage().EvalV8(t.Context(), `window.createPasskey()`); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		step(1)
		if tab.passkeyPrompt() != nil {
			break
		}
	}
	pr := tab.passkeyPrompt()
	if pr == nil || pr.Kind != "create" || pr.UserName != "darian@godeep.test" {
		t.Fatalf("expected create passkey prompt, got %+v", pr)
	}

	// Press Return to confirm creation.
	r.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	for range 40 {
		step(1)
		if s, _ := tab.WebPage().EvalV8(t.Context(), `window.__state`); s == "created" {
			break
		}
	}
	if s, _ := tab.WebPage().EvalV8(t.Context(), `window.__state`); s != "created" {
		t.Fatalf("passkey create state = %q, want created", s)
	}

	// Verify encrypted passkey is stored in godeep.db.
	list, err := st.WebPasskeyList(t.Context())
	if err != nil || len(list) != 1 || list[0].UserName != "darian@godeep.test" {
		t.Fatalf("WebPasskeyList = %+v, %v", list, err)
	}

	// Start passkey sign-in -> picker sheet appears -> confirm with Return.
	if _, err := tab.WebPage().EvalV8(t.Context(), `window.getPasskey()`); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		step(1)
		if tab.passkeyPrompt() != nil {
			break
		}
	}
	pr = tab.passkeyPrompt()
	if pr == nil || pr.Kind != "get" || len(pr.Candidates) != 1 {
		t.Fatalf("expected get passkey prompt with 1 candidate, got %+v", pr)
	}
	r.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	for range 40 {
		step(1)
		if s, _ := tab.WebPage().EvalV8(t.Context(), `window.__state`); s == "got" {
			break
		}
	}
	same, _ := tab.WebPage().EvalV8(t.Context(), `window.__state + ":" + (window.__createdID === window.__gotID)`)
	if same != "got:true" {
		t.Fatalf("passkey sign-in result = %q, want got:true", same)
	}

	// Start another get and cancel with Escape -> NotAllowedError.
	if _, err := tab.WebPage().EvalV8(t.Context(), `window.getPasskey()`); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		step(1)
		if tab.passkeyPrompt() != nil {
			break
		}
	}
	r.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	for range 40 {
		step(1)
		if s, _ := tab.WebPage().EvalV8(t.Context(), `window.__state`); strings.HasPrefix(s, "err:") {
			break
		}
	}
	if s, _ := tab.WebPage().EvalV8(t.Context(), `window.__state`); !strings.HasPrefix(s, "err:NotAllowedError") {
		t.Fatalf("expected NotAllowedError on cancel, got %q", s)
	}

	// Open Password Manager and verify passkey is rendered.
	tab.navigate(PasswordsURL, true)
	r.run()
	htmlText := r.eval(`document.body.innerText`)
	if !strings.Contains(htmlText, "Passkeys") || !strings.Contains(htmlText, "darian@godeep.test") {
		t.Fatalf("Password Manager missing passkey:\n%s", htmlText)
	}
}
