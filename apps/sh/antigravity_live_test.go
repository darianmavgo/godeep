//go:build !godeep

package sh

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"godeep/net/hostnet"
)

// TestAntigravityLive verifies agy end-to-end against the real Gemini API
// using configured GEMINI_API_KEY or Google OAuth credentials in godeep.db.
// AGY_LIVE=1 runs it.
func TestAntigravityLive(t *testing.T) {
	if os.Getenv("AGY_LIVE") != "1" {
		t.Skip("set AGY_LIVE=1 to call the real Gemini API via agy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := Env{Out: &bytes.Buffer{}, Net: hostnet.Net{}}
	buf := env.Out.(*bytes.Buffer)

	err := antigravityCmd(ctx, env, nil, []string{"-p", "--no-tools", "Reply with the single word pong."})
	out := buf.String()
	st, _ := antigravityLoad(ctx, env)
	if st.oauth != nil {
		out = redactAntigravity(out, st.oauth, st.apiKey)
		if err != nil {
			err = errorsNew(redactAntigravity(err.Error(), st.oauth, st.apiKey))
		}
	}
	if err != nil {
		t.Fatalf("agy prompt: %v\n%s", err, out)
	}
	if !strings.Contains(strings.ToLower(out), "pong") {
		t.Fatalf("reply:\n%s", out)
	}
	if st.apiKey != "" && strings.Contains(out, st.apiKey) {
		t.Fatal("output included API key")
	}
	for _, db := range mustStores(t, ctx) {
		res, err := db.Query(ctx, "SELECT key, value FROM antigravity_auth", false)
		if err != nil {
			t.Fatal(db.Path(), err)
		}
		for _, row := range res.Rows {
			dump := strings.Join(row, " ")
			if st.apiKey != "" && strings.Contains(dump, st.apiKey) {
				t.Fatalf("%s view included api_key", db.Path())
			}
			if st.oauth != nil {
				for _, k := range []string{"access_token", "refresh_token", "client_secret"} {
					if v := firstString(st.oauth, k); len(v) > 6 && strings.Contains(dump, v) {
						t.Fatalf("%s view included %s", db.Path(), k)
					}
				}
			}
		}
	}
}
