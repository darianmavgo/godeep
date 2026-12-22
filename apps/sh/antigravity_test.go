package sh

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
	"godeep/pkg/gooutside"
	"godeep/pkg/settings"
)

func TestAntigravityParseAndExpiry(t *testing.T) {
	// 1. Standard oauth_creds.json with access_token and expiry_date.
	raw := []byte(`{"access_token":"ya29.access-test","refresh_token":"1//refresh-test","expiry_date":1000,"client_id":"cid-1.apps.googleusercontent.com","client_secret":"csec-secret-val"}`)
	o, err := parseGoogleOAuth(raw)
	if err != nil {
		t.Fatal(err)
	}
	if firstString(o, "access_token") != "ya29.access-test" || firstString(o, "client_id") != "cid-1.apps.googleusercontent.com" {
		t.Fatalf("parsed %#v", o)
	}
	now := time.UnixMilli(1000).Add(time.Hour)
	if googleTokenFresh(o, now) {
		t.Fatal("expired token looked fresh")
	}
	if !strings.Contains(googleExpiryText(o, now), "expired") {
		t.Fatal(googleExpiryText(o, now))
	}
	o["expiry_date"] = now.Add(2 * time.Hour).UnixMilli()
	normalizeGoogleOAuth(o)
	if !googleTokenFresh(o, now) {
		t.Fatal("future token looked expired")
	}

	// 2. Google Application Default Credentials (authorized_user: no access_token yet, refreshable).
	adc := []byte(`{"type":"authorized_user","client_id":"adc-cid","client_secret":"adc-secret","refresh_token":"1//adc-refresh","quota_project_id":"my-gcp-proj"}`)
	ao, err := parseGoogleOAuth(adc)
	if err != nil {
		t.Fatalf("parse ADC: %v", err)
	}
	if googleTokenFresh(ao, now) {
		t.Fatal("ADC without access_token looked fresh")
	}
	if !strings.Contains(googleExpiryText(ao, now), "refreshable") {
		t.Fatalf("ADC expiry text = %q", googleExpiryText(ao, now))
	}

	// 3. Google OAuth client download JSON (installed/web without tokens).
	clientJSON := []byte(`{"installed":{"client_id":"desk-cid.apps.googleusercontent.com","client_secret":"desk-secret"}}`)
	if _, err := parseGoogleOAuth(clientJSON); err == nil {
		t.Fatal("client-only JSON accepted as oauth token")
	}
	cid, csec, ok := parseGoogleClientConfig(clientJSON)
	if !ok || cid != "desk-cid.apps.googleusercontent.com" || csec != "desk-secret" {
		t.Fatalf("parseGoogleClientConfig = (%q, %q, %v)", cid, csec, ok)
	}

	// 4. Redaction strips access_token, refresh_token, client_secret.
	msg := redactAntigravity("err ya29.access-test and 1//refresh-test and csec-secret-val", o)
	for _, secret := range []string{"ya29.access-test", "1//refresh-test", "csec-secret-val"} {
		if strings.Contains(msg, secret) {
			t.Fatalf("redactAntigravity leaked %q in %q", secret, msg)
		}
	}
}

func TestAntigravityPKCEAndCodeExtract(t *testing.T) {
	verifier, challenge, err := generatePKCE()
	if err != nil {
		t.Fatal(err)
	}
	if len(verifier) < 32 || len(challenge) < 32 || verifier == challenge {
		t.Fatalf("unexpected PKCE pair: len=%d/%d", len(verifier), len(challenge))
	}
	u := buildGoogleAuthURL("cid-123", "http://127.0.0.1:9999/callback", googleDefaultScope, challenge, "st-xyz")
	for _, want := range []string{
		googleAuthURL,
		"client_id=cid-123",
		"code_challenge_method=S256",
		"access_type=offline",
		"state=st-xyz",
	} {
		if !strings.Contains(u, want) {
			t.Fatalf("auth URL missing %q: %s", want, u)
		}
	}

	code, err := extractOAuthCode("http://127.0.0.1:9999/callback?state=st-xyz&code=4/0AbC123", "st-xyz")
	if err != nil || code != "4/0AbC123" {
		t.Fatalf("extractOAuthCode URL = (%q, %v)", code, err)
	}
	if _, err := extractOAuthCode("http://127.0.0.1:9999/callback?state=wrong&code=abc", "st-xyz"); err == nil {
		t.Fatal("accepted mismatched state")
	}
	if _, err := extractOAuthCode("http://127.0.0.1:9999/callback?error=access_denied", "st-xyz"); err == nil {
		t.Fatal("accepted OAuth error")
	}
	rawCode, err := extractOAuthCode("4/0PlainCode", "st-xyz")
	if err != nil || rawCode != "4/0PlainCode" {
		t.Fatalf("extractOAuthCode raw = (%q, %v)", rawCode, err)
	}
}

func TestAntigravityAuthViewAndClientMerge(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	t.Setenv("ANTIGRAVITY_API_KEY", "")
	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", "")
	t.Setenv("GOOGLE_OAUTH_CLIENT_SECRET", "")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	t.Setenv("GEMINI_OAUTH_CREDS", t.TempDir()+"/missing.json")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", t.TempDir()+"/missing_adc.json")
	t.Setenv("CLOUDSDK_CONFIG", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	ns.Mount("GODEEPDATA", memfs.New("GODEEPDATA"))
	var out bytes.Buffer
	env := Env{FS: ns, Out: &out}

	st, err := godeepDB(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	// Seed once, then clear any embedded GEMINI_API_KEY from this test's memfs
	// DB so OAuth status & merge behavior is tested deterministically.
	imageSecrets(ctx, st)
	_ = st.DeleteSecret(ctx, "GEMINI_API_KEY")
	_ = st.DeleteSecret(ctx, "GOOGLE_API_KEY")
	_ = st.DeleteSecret(ctx, "ANTIGRAVITY_API_KEY")
	// Store an OAuth token without client_id (like ~/.gemini/oauth_creds.json),
	// then attach client_id/secret + project via agy auth client/project.
	oauth := map[string]any{
		"access_token":  "ya29.view-secret-token",
		"refresh_token": "1//view-refresh-token",
		"expiry_date":   time.Now().Add(time.Hour).UnixMilli(),
	}
	if err := st.Put(ctx, settings.Antigravity, "oauth", oauth); err != nil {
		t.Fatal(err)
	}
	if err := antigravityAuth(ctx, env, []string{"client", "my-client-id", "my-client-secret-value"}); err != nil {
		t.Fatal(err)
	}
	if err := antigravityAuth(ctx, env, []string{"project", "my-gcp-project"}); err != nil {
		t.Fatal(err)
	}

	// Verify antigravity_auth SQL view redacts tokens and client_secret.
	res, err := st.Query(ctx, "SELECT key, value FROM antigravity_auth ORDER BY key", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range res.Rows {
		dump := strings.Join(row, " ")
		for _, secret := range []string{"ya29.view-secret-token", "1//view-refresh-token", "my-client-secret-value"} {
			if strings.Contains(dump, secret) {
				t.Fatalf("antigravity_auth view leaked secret %q: %s", secret, dump)
			}
		}
	}

	// Verify antigravityLoad merges client_id, client_secret, and quotaProject.
	loaded, err := antigravityLoad(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if firstString(loaded.oauth, "client_id") != "my-client-id" ||
		firstString(loaded.oauth, "client_secret") != "my-client-secret-value" ||
		loaded.quotaProject != "my-gcp-project" {
		t.Fatalf("loaded = %+v", loaded)
	}

	// Verify status reports auto-refresh ready and project.
	out.Reset()
	if err := antigravityAuth(ctx, env, nil); err != nil {
		t.Fatal(err)
	}
	gotStatus := out.String()
	if !strings.Contains(gotStatus, "auto-refresh ready") || !strings.Contains(gotStatus, "project my-gcp-project") {
		t.Fatalf("status output:\n%s", gotStatus)
	}

	// Verify agy auth peer stores, resolves, and clears GoOutside peer.
	out.Reset()
	if err := antigravityAuth(ctx, env, []string{"peer", "10.0.0.5:5640"}); err != nil {
		t.Fatal(err)
	}
	if got := antigravityResolvePeer(ctx, env, ""); got != "10.0.0.5:5640" {
		t.Fatalf("antigravityResolvePeer = %q", got)
	}
	if got := antigravityResolvePeer(ctx, env, "override:5640"); got != "override:5640" {
		t.Fatalf("antigravityResolvePeer flag = %q", got)
	}
	if err := antigravityAuth(ctx, env, []string{"peer", "clear"}); err != nil {
		t.Fatal(err)
	}
	if got := antigravityResolvePeer(ctx, env, ""); got != "" {
		t.Fatalf("peer not cleared: %q", got)
	}

	// Verify applyFetchedSecrets merges newer secrets, fresher OAuth, and config without leaking values.
	newer := time.Now().Add(2 * time.Hour).UnixMilli()
	bundle := gooutside.SecretsBundle{
		Secrets: map[string]gooutside.SecretItem{
			"GEMINI_API_KEY": {Value: "AIzaFetchedSecret999999", Source: "peer", Updated: time.Now().UTC()},
		},
		OAuth: map[string]map[string]any{
			"antigravity": {"access_token": "ya29.newer-token", "expiry_date": newer},
		},
		Config: map[string]map[string]string{
			"antigravity": {"project": "fetched-proj"},
		},
	}
	summary, err := applyFetchedSecrets(ctx, env, st, "dev-host:5640", bundle)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(summary, ",")
	for _, want := range []string{"GEMINI_API_KEY", "antigravity/oauth", "antigravity/project"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("summary missing %q: %v", want, summary)
		}
	}
	if strings.Contains(joined, "AIzaFetchedSecret999999") || strings.Contains(joined, "ya29.newer-token") {
		t.Fatalf("summary leaked secret: %s", joined)
	}
	gotKey, ok, err := st.Secret(ctx, "GEMINI_API_KEY")
	if err != nil || !ok || gotKey != "AIzaFetchedSecret999999" {
		t.Fatalf("stored fetched key = (%q, %v, %v)", gotKey, ok, err)
	}
}
