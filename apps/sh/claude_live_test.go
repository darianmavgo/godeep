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
	"godeep/pkg/settings"
)

// TestClaudeLive imports this machine's Claude Code credentials into
// godeep.db, refreshes the access token, and asks for one word.
// CLAUDE_LIVE=1 runs it. A normal test run does not: a refresh token
// works once, and the call spends a request.
func TestClaudeLive(t *testing.T) {
	if os.Getenv("CLAUDE_LIVE") != "1" {
		t.Skip("set CLAUDE_LIVE=1 to import credentials and call the API")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	env := Env{Out: &bytes.Buffer{}, Net: hostnet.Net{}}
	if err := claudeCmd(ctx, env, nil, []string{"auth", "import"}); err != nil {
		t.Fatal(err)
	}
	buf := env.Out.(*bytes.Buffer)
	importOut := buf.String()
	if !strings.Contains(importOut, "stored oauth") {
		t.Fatalf("import output:\n%s", importOut)
	}
	buf.Reset()
	err := claudeCmd(ctx, env, nil, []string{"Reply with the single word pong."})
	out := buf.String()
	raw, _ := readClaudeHostFile()
	oauth, perr := parseClaudeCredentials(raw)
	if perr == nil {
		out = redactClaude(out, oauth)
		if err != nil {
			err = errorsNew(redactClaude(err.Error(), oauth))
		}
	}
	if err != nil {
		t.Fatalf("prompt: %v\n%s", err, out)
	}
	if !strings.Contains(strings.ToLower(out), "pong") {
		t.Fatalf("reply:\n%s", out)
	}
	if strings.Contains(out, "sk-ant") {
		t.Fatal("output included a credential")
	}
	for _, st := range mustStores(t, ctx) {
		res, err := st.Query(ctx, "SELECT subscription, tier FROM claude_auth", false)
		if err != nil {
			t.Fatal(st.Path(), err)
		}
		if len(res.Rows) != 1 || res.Rows[0][0] == "" {
			t.Fatalf("%s view %#v", st.Path(), res.Rows)
		}
		dump := strings.Join(res.Rows[0], " ")
		if oauth != nil && (strings.Contains(dump, oauthString(oauth, "accessToken")) || strings.Contains(dump, oauthString(oauth, "refreshToken"))) {
			t.Fatalf("%s view included a token", st.Path())
		}
		t.Log(st.Path(), dump)
	}
}

func mustStores(t *testing.T, ctx context.Context) []*settings.Store {
	t.Helper()
	st, err := claudeHostStores(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func errorsNew(s string) error { return &liveErr{s} }

type liveErr struct{ s string }

func (e *liveErr) Error() string { return e.s }
