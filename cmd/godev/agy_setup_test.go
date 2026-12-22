package godev

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpsertDotenvKey(t *testing.T) {
	p := filepath.Join(t.TempDir(), "secrets.env")
	initial := "# private keys\nANTHROPIC_API_KEY=old-ant\nGEMINI_API_KEY=old-gem\n"
	if err := os.WriteFile(p, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := upsertDotenvKey(p, "GEMINI_API_KEY", "AIzaNewKey1234567890"); err != nil {
		t.Fatal(err)
	}
	if err := upsertDotenvKey(p, "XAI_API_KEY", "xai-new-key"); err != nil {
		t.Fatal(err)
	}
	gotBytes, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	got := string(gotBytes)
	for _, want := range []string{"# private keys", "ANTHROPIC_API_KEY=old-ant", "GEMINI_API_KEY=AIzaNewKey1234567890", "XAI_API_KEY=xai-new-key"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "old-gem") {
		t.Fatalf("old key survived:\n%s", got)
	}
}

func TestParseGcloudAPIKeyJSON(t *testing.T) {
	raw := []byte("Creating key...\n{\"done\":true,\"response\":{\"name\":\"projects/1/locations/global/keys/abc\",\"keyString\":\"AIzaMintedKey1234567890\"}}\n")
	k, name, err := parseGcloudAPIKeyJSON(raw)
	if err != nil || k != "AIzaMintedKey1234567890" || name != "projects/1/locations/global/keys/abc" {
		t.Fatalf("parseGcloudAPIKeyJSON = (%q, %q, %v)", k, name, err)
	}
	if _, _, err := parseGcloudAPIKeyJSON([]byte("no json here")); err == nil {
		t.Fatal("accepted non-JSON output")
	}
}

func TestValidateGeminiKeyFormat(t *testing.T) {
	if err := validateGeminiKeyFormat("AIzaSyA1234567890abcdef"); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	for _, bad := range []string{"", "   ", "short", "AIza with spaces 123456"} {
		if err := validateGeminiKeyFormat(bad); err == nil {
			t.Fatalf("accepted bad key %q", bad)
		}
	}
}
