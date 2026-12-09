package sh

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/ai"
	"godeep/pkg/settings"
)

func TestClaudeParseAndExpiry(t *testing.T) {
	raw := []byte(`{"claudeAiOauth":{"accessToken":"access-token-test","refreshToken":"refresh-token-test","expiresAt":1000,"subscriptionType":"pro","rateLimitTier":"default_claude_ai"}}`)
	o, err := parseClaudeCredentials(raw)
	if err != nil {
		t.Fatal(err)
	}
	if oauthString(o, "subscriptionType") != "pro" || oauthString(o, "accessToken") != "access-token-test" {
		t.Fatalf("parsed %#v", o)
	}
	now := time.UnixMilli(1000).Add(time.Hour)
	if claudeTokenFresh(o, now) {
		t.Fatal("expired token looked fresh")
	}
	if !strings.Contains(claudeExpiryText(o, now), "expired") {
		t.Fatal(claudeExpiryText(o, now))
	}
	o["expiresAt"] = now.Add(2 * time.Hour).UnixMilli()
	normalizeOAuth(o)
	if !claudeTokenFresh(o, now) {
		t.Fatal("future token looked expired")
	}
	if _, err := parseClaudeCredentials([]byte(`{"claudeAiOauth":{}}`)); err == nil {
		t.Fatal("empty oauth accepted")
	}
	msg := redactClaude("token access-token-test and refresh-token-test", o)
	if strings.Contains(msg, "access-token-test") || strings.Contains(msg, "refresh-token-test") {
		t.Fatalf("redact left a token: %s", msg)
	}
	hdr := http.Header{}
	hdr.Set("retry-after", "10")
	hdr.Set("anthropic-ratelimit-unified-7d-status", "rejected")
	_, err = ai.ParseAnthropicResponse([]byte(`{"type":"error","error":{"type":"rate_limit_error","message":"weekly cap"}}`), 429, hdr)
	if err == nil || !strings.Contains(err.Error(), "weekly cap") || !strings.Contains(err.Error(), "weekly limit reached") || !strings.Contains(err.Error(), "retry after 10s") {
		t.Fatalf("rate limit error: %v", err)
	}
}

func TestClaudeAuthView(t *testing.T) {
	ctx := context.Background()
	s := settings.Open(memfs.New("GODEEPDATA"))
	oauth := map[string]any{
		"accessToken":      "access-token-test",
		"refreshToken":     "refresh-token-test",
		"expiresAt":        int64(1_700_000_000_000),
		"subscriptionType": "pro",
		"rateLimitTier":    "default_claude_ai",
	}
	if err := s.Put(ctx, settings.Claude, "oauth", oauth); err != nil {
		t.Fatal(err)
	}
	res, err := s.Query(ctx, "SELECT subscription, tier, expires_at FROM claude_auth", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 {
		t.Fatalf("rows %#v", res.Rows)
	}
	got := strings.Join(res.Rows[0], " ")
	if got != "pro default_claude_ai 1700000000000" {
		t.Fatalf("view %q", got)
	}
	if strings.Contains(got, "access-token-test") || strings.Contains(got, "refresh-token-test") {
		t.Fatalf("view included a token: %s", got)
	}
	var back map[string]any
	ok, err := s.Get(ctx, settings.Claude, "oauth", &back)
	if err != nil || !ok || oauthString(back, "accessToken") != "access-token-test" {
		t.Fatalf("get %v %v %#v", ok, err, back)
	}
}
