//go:build !godeep

package sh

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/tty"
	"godeep/kernel/vfs"
	"godeep/net/hostnet"
	"godeep/pkg/ai"
)

func TestAIHotkeyOpensProvider(t *testing.T) {
	all := ai.AllProviders()
	if got := all[aiHotkeyArg(false, false)]; got != ai.ProviderClaude {
		t.Fatalf("Super+A opens %s", got)
	}
	if got := all[aiHotkeyArg(false, true)]; got != ai.ProviderGrok {
		t.Fatalf("Super+Shift+A opens %s", got)
	}
	if got := all[aiHotkeyArg(true, true)]; got != ai.ProviderAntigravity {
		t.Fatalf("Super+Alt+A opens %s", got)
	}
}

func TestAIStreamAndWriteAsksFirst(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path %s", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "test-key" {
			t.Errorf("x-api-key %q", r.Header.Get("x-api-key"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch calls {
		case 1:
			fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi \"}}\n\n")
			fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"GoDeep\"}}\n\n")
			fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
		case 2:
			fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"write_file\",\"input\":{}}}\n\n")
			partial := `{"path":"ram:/secret.txt","content":"do-not-write"}`
			fmt.Fprintf(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":%q}}\n\n", partial)
			fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
			fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"}}\n\n")
		default:
			fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"declined\"}}\n\n")
			fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
		}
	}))
	defer srv.Close()

	ns := vfs.New(context.Background(), nil)
	ns.Mount("GODEEPDATA", memfs.New("GODEEPDATA"))
	ram := memfs.New("ram")
	ns.Mount("ram", ram)
	env := Env{
		Net: hostnet.Net{},
		FS:  ns,
		EnvVars: []string{
			"ANTHROPIC_API_KEY=test-key",
			"ANTHROPIC_BASE_URL=" + srv.URL,
		},
	}

	var streamed bytes.Buffer
	env.Out = &streamed
	sess := &ai.Session{ID: "t1", Provider: ai.ProviderClaude, Model: "claude-test"}
	if err := aiTurn(context.Background(), env, nil, sess, &aiOpts{maxTurns: 1, noTools: true}, "hi"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(streamed.String(), "Hi GoDeep") {
		t.Fatalf("streamed %q", streamed.String())
	}

	in := make(chan byte, 8)
	term := tty.New(in, ioDiscard{}, false)
	t.Cleanup(term.Close)
	go func() {
		for _, b := range []byte("n\n") {
			in <- b
		}
	}()
	var asked bytes.Buffer
	env.TTY = term
	env.Out = &asked
	sess = &ai.Session{ID: "t2", Provider: ai.ProviderClaude, Model: "claude-test"}
	if err := aiTurn(context.Background(), env, nil, sess, &aiOpts{maxTurns: 2}, "write a file"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asked.String(), "allow?") || !strings.Contains(asked.String(), "declined") {
		t.Fatalf("approval transcript:\n%s", asked.String())
	}
	if _, err := ram.Open("secret.txt"); err == nil {
		t.Fatal("write_file ran before the user allowed it")
	}
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }
