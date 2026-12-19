package sh

import (
	"context"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/ai"
	"godeep/pkg/settings"
)

func TestAIToolOutputLines(t *testing.T) {
	got := aiFirstLine(ai.ToolResult{Content: "one\ntwo\nthree\n"})
	if got != "one (+2 lines)" {
		t.Fatalf("aiFirstLine = %q", got)
	}
	got = aiFirstLine(ai.ToolResult{Content: strings.Repeat("x", 150), IsError: true})
	if !strings.HasPrefix(got, "error: ") || !strings.HasSuffix(got, "...") || len(got) != len("error: ")+100 {
		t.Fatalf("aiFirstLine long error = %q", got)
	}
	clip := aiClipLines("a\nb\nc\nd\n", 2)
	if clip != "  a\n  b\n  … (2 more lines)" {
		t.Fatalf("aiClipLines = %q", clip)
	}
	if aiClipLines("a\nb", 5) != "  a\n  b" {
		t.Fatalf("aiClipLines short = %q", aiClipLines("a\nb", 5))
	}
	if aiPaint(Env{}, aiRed, "plain") != "plain" {
		t.Fatal("aiPaint colored output with no terminal")
	}
}

func TestAIBuiltinsRegistered(t *testing.T) {
	for _, name := range []string{"claude", "grok", "antigravity", "agy", "gemini", "ai"} {
		if _, ok := builtins[name]; !ok {
			t.Errorf("builtin %q not registered", name)
		}
	}
	for _, p := range ai.AllProviders() {
		if !strings.Contains(aiUsage(p), string(p)+" auth") {
			t.Errorf("usage for %s: %q", p, aiUsage(p))
		}
	}
}

func TestParseGrokOAuthAndMergeImageAIAuth(t *testing.T) {
	raw := []byte(`{"https://auth.x.ai::cid":{"key":"g-jwt-token","refresh_token":"g-ref","expires_at":"2026-12-13T19:49:12Z"}}`)
	got, err := parseGrokOAuth(raw)
	if err != nil {
		t.Fatal(err)
	}
	if firstString(got, "key") != "g-jwt-token" || grokExpiry(got) <= 0 {
		t.Fatalf("parsed grok = %#v", got)
	}

	ctx := context.Background()
	st := settings.Open(memfs.New("GODEEPDATA"))
	mergeImageAIAuth(ctx, st, map[string]map[string]any{
		"grok": got,
	})
	var stored map[string]any
	ok, err := st.Get(ctx, settings.Grok, "oauth", &stored)
	if err != nil || !ok || firstString(stored, "key") != "g-jwt-token" {
		t.Fatalf("stored grok = %#v ok=%v err=%v", stored, ok, err)
	}
	// An older embedded token must not overwrite a fresher one in godeep.db.
	mergeImageAIAuth(ctx, st, map[string]map[string]any{
		"grok": {"key": "older-token", "expiresAt": int64(1000)},
	})
	stored = nil
	ok, err = st.Get(ctx, settings.Grok, "oauth", &stored)
	if err != nil || !ok || firstString(stored, "key") != "g-jwt-token" {
		t.Fatalf("older token overwrote newer: %#v ok=%v err=%v", stored, ok, err)
	}
}
