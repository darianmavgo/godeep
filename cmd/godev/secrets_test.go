package godev

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

func TestParseDotenvBytes(t *testing.T) {
	raw := []byte(`
# comment
ANTHROPIC_API_KEY="sk-ant-1"
export XAI_API_KEY='xai-2'
GEMINI_API_KEY = AIza-3
EMPTY=
# COMMENTED_OUT=nope
`)
	got := parseDotenvBytes(raw)
	if got["ANTHROPIC_API_KEY"] != "sk-ant-1" || got["XAI_API_KEY"] != "xai-2" || got["GEMINI_API_KEY"] != "AIza-3" {
		t.Fatalf("parsed = %#v", got)
	}
	if _, ok := got["EMPTY"]; ok {
		t.Fatalf("EMPTY should be skipped: %#v", got)
	}
	if _, ok := got["COMMENTED_OUT"]; ok {
		t.Fatalf("COMMENTED_OUT should be skipped: %#v", got)
	}
}

func TestParsePrivateAIAuth(t *testing.T) {
	claude, err := parsePrivateClaudeAuth([]byte(`{"claudeAiOauth":{"accessToken":"tok-c","refreshToken":"ref-c","expiresAt":1797075120104}}`))
	if err != nil || mapFirstStr(claude, "accessToken") != "tok-c" || oauthExpiryMS(claude) != 1797075120104 {
		t.Fatalf("claude = %#v err=%v", claude, err)
	}

	grok, err := parsePrivateGrokAuth([]byte(`{
		"https://auth.x.ai::old": {"key":"tok-old","expires_at":"2026-12-10T00:00:00Z"},
		"https://auth.x.ai::new": {"key":"tok-new","refresh_token":"ref-g","expires_at":"2026-12-13T19:49:12Z"}
	}`))
	if err != nil || mapFirstStr(grok, "key") != "tok-new" || oauthExpiryMS(grok) <= 0 {
		t.Fatalf("grok = %#v err=%v", grok, err)
	}

	ag, err := parsePrivateAntigravityAuth([]byte(`{"access_token":"tok-a","refresh_token":"ref-a","expiry_date":1796598753781}`))
	if err != nil || mapFirstStr(ag, "access_token") != "tok-a" || oauthExpiryMS(ag) != 1796598753781 {
		t.Fatalf("antigravity = %#v err=%v", ag, err)
	}
}

func TestSecretsReadsPrivateDir(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	hostDir := t.TempDir()
	dataDir := t.TempDir()
	privDir := t.TempDir()

	if err := os.MkdirAll(filepath.Join(root, "apps/sh/secrets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(privDir, "ai"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(privDir, "secrets.env"), []byte("XAI_API_KEY=xai-from-private\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(privDir, "ai/claude.credentials.json"),
		[]byte(`{"claudeAiOauth":{"accessToken":"c-tok","refreshToken":"c-ref","expiresAt":1800000000000}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(privDir, "ai/grok.auth.json"),
		[]byte(`{"https://auth.x.ai::cid":{"key":"g-tok","refresh_token":"g-ref","expires_at":"2026-12-13T19:49:12Z"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(privDir, "ai/antigravity.oauth_creds.json"),
		[]byte(`{"access_token":"a-tok","refresh_token":"a-ref","expiry_date":1796598753781}`), 0o600); err != nil {
		t.Fatal(err)
	}

	hostVol, err := hostdir.Open(hostDir)
	if err != nil {
		t.Fatal(err)
	}
	defer hostVol.Close()
	dataVol, err := hostdir.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer dataVol.Close()
	// Create GODEEPDATA's godeep.db so godeepDataStore discovers it.
	dataStore := settings.Open(dataVol)
	if err := dataStore.Put(ctx, settings.Env, "INIT", "1"); err != nil {
		t.Fatal(err)
	}

	r := &Run{
		ctx:  ctx,
		root: root,
		vars: &Vars{
			args: map[string]string{
				"PRIVATE_DIR":    privDir,
				"GODEEPDATA_MNT": dataDir,
			},
			saved: map[string]string{},
			store: settings.Open(hostVol),
		},
	}
	all, err := r.secrets()
	if err != nil {
		t.Fatal(err)
	}
	if all["XAI_API_KEY"].Value != "xai-from-private" {
		t.Fatalf("XAI_API_KEY = %#v", all["XAI_API_KEY"])
	}
	if v, ok, err := dataStore.Secret(ctx, "XAI_API_KEY"); err != nil || !ok || v != "xai-from-private" {
		t.Fatalf("GODEEPDATA secret = %q %v %v", v, ok, err)
	}

	rawAI, err := os.ReadFile(filepath.Join(root, imageAIAuthFile))
	if err != nil {
		t.Fatal(err)
	}
	var embedded map[string]map[string]any
	if err := json.Unmarshal(rawAI, &embedded); err != nil {
		t.Fatal(err)
	}
	if mapFirstStr(embedded["claude"], "accessToken") != "c-tok" ||
		mapFirstStr(embedded["grok"], "key") != "g-tok" ||
		mapFirstStr(embedded["antigravity"], "access_token") != "a-tok" {
		t.Fatalf("embedded ai_auth = %#v", embedded)
	}
	for _, tc := range []struct {
		ns, field, want string
	}{
		{settings.Claude, "accessToken", "c-tok"},
		{settings.Grok, "key", "g-tok"},
		{settings.Antigravity, "access_token", "a-tok"},
	} {
		var m map[string]any
		ok, err := dataStore.Get(ctx, tc.ns, "oauth", &m)
		if err != nil || !ok || mapFirstStr(m, tc.field) != tc.want {
			t.Fatalf("GODEEPDATA %s oauth = %#v ok=%v err=%v", tc.ns, m, ok, err)
		}
	}
}
