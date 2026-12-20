package godev

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestFleetNodeAndPeerFederation(t *testing.T) {
	// Resolve repo root from cmd/godev.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join(wd, "..", ".."))

	// Stand up a real local peer HTTP server on 127.0.0.1:0.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen 127.0.0.1:0: %v", err)
	}
	srv := httptest.NewUnstartedServer(newFleetMux(repoRoot, nil))
	srv.Listener = ln
	srv.Start()
	defer srv.Close()

	snap := collectFleetSnapshot(context.Background(), repoRoot, []string{srv.URL})
	if len(snap.Nodes) != 2 {
		t.Fatalf("nodes = %d, want 2 (local + peer)", len(snap.Nodes))
	}
	for i, n := range snap.Nodes {
		if !n.Online {
			t.Fatalf("node[%d] offline: %s", i, n.Error)
		}
		if len(n.Worktrees) == 0 {
			t.Fatalf("node[%d] reported 0 worktrees", i)
		}
		if len(n.Commits) == 0 {
			t.Fatalf("node[%d] reported 0 commits", i)
		}
		if n.Progress == nil || n.Progress.TotalCaps == 0 {
			t.Fatalf("node[%d] missing progress.db summary: %+v", i, n.Progress)
		}
	}

	// Verify /api/fleet JSON endpoint directly.
	resp, err := http.Get(srv.URL + "/api/fleet")
	if err != nil {
		t.Fatalf("GET /api/fleet: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/fleet status = %d", resp.StatusCode)
	}
	var decoded FleetSnapshot
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		t.Fatalf("decode /api/fleet: %v", err)
	}
	if len(decoded.Nodes) != 1 || !decoded.Nodes[0].Online {
		t.Fatalf("unexpected /api/fleet payload: %+v", decoded)
	}
}

func TestInferAgent(t *testing.T) {
	if got := inferAgent("agent/win11-claude/oauth", ""); got != "claude" {
		t.Errorf("got %q, want claude", got)
	}
	if got := inferAgent("main", "Co-Authored-By: Gemini <noreply@google.com>"); got != "gemini" {
		t.Errorf("got %q, want gemini", got)
	}
	if got := inferAgent("agent/grok/net", ""); got != "grok" {
		t.Errorf("got %q, want grok", got)
	}
}
