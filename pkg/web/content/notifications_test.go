package content

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestNotificationsPermissionAndShow(t *testing.T) {
	var mu sync.Mutex
	state := "prompt"
	asked := 0
	var gotTitle, gotBody string

	perms := Permissions{
		Ask: func(_ context.Context, site string, kinds ...string) bool {
			mu.Lock()
			defer mu.Unlock()
			asked++
			if len(kinds) == 1 && kinds[0] == Notifications {
				state = "granted"
				return true
			}
			return false
		},
		Answer: func(_, kind string) string {
			mu.Lock()
			defer mu.Unlock()
			if kind == Notifications {
				return state
			}
			return "denied"
		},
		Notify: func(title, body string) {
			mu.Lock()
			defer mu.Unlock()
			gotTitle, gotBody = title, body
		},
	}

	p, err := LoadHTMLWithOptions(t.Context(), "https://mail.google.com/mail/", `<!doctype html><body>hi</body>`, Options{
		ViewportWidth:  400,
		ViewportHeight: 300,
		WallClock:      true,
		Permissions:    perms,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	eval(t, p, `
		window.initial = Notification.permission;
		window.cbResult = "";
		window.promiseResult = "";
		window.shown = false;
		Notification.requestPermission(function(r) { window.cbResult = r; }).then(function(r) {
			window.promiseResult = r;
			var n = new Notification("Gmail", { body: "New message" });
			n.onshow = function() { window.shown = true; };
		});
		""
	`)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p.Tick()
		if eval(t, p, `window.shown ? "yes" : ""`) == "yes" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	check := func(expr, want string) {
		t.Helper()
		if v := eval(t, p, expr); v != want {
			t.Errorf("%s = %q, want %q", expr, v, want)
		}
	}
	check(`window.initial`, "default")
	check(`window.cbResult`, "granted")
	check(`window.promiseResult`, "granted")
	check(`Notification.permission`, "granted")
	check(`String(window.shown)`, "true")

	mu.Lock()
	defer mu.Unlock()
	if asked != 1 || gotTitle != "Gmail" || gotBody != "New message" {
		t.Fatalf("asked=%d title=%q body=%q, want 1, Gmail, New message", asked, gotTitle, gotBody)
	}
}
