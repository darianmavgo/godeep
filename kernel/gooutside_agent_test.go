//go:build !godeep

package kernel

import (
	"strings"
	"testing"

	"godeep/pkg/gooutside"
)

func TestBuildHostAgentCommand(t *testing.T) {
	bin, args, err := buildHostAgentCommand(gooutside.AgentRequest{
		Agent:        "agy",
		Prompt:       "summarize dmesg",
		Model:        "gemini-2.5-pro",
		Mode:         "auto",
		Conversation: "conv-42",
	})
	if err != nil {
		t.Fatal(err)
	}
	if bin != "agy" {
		t.Fatalf("bin = %q", bin)
	}
	got := strings.Join(args, " ")
	want := "-p --output-format text --model gemini-2.5-pro --mode auto --resume conv-42 summarize dmesg"
	if got != want {
		t.Fatalf("args = %q, want %q", got, want)
	}

	if _, _, err := buildHostAgentCommand(gooutside.AgentRequest{Agent: "sh", Prompt: "id"}); err == nil {
		t.Fatal("accepted non-allowlisted agent binary")
	}
	if _, _, err := buildHostAgentCommand(gooutside.AgentRequest{Agent: "agy", Prompt: "hi", Mode: "invalid"}); err == nil {
		t.Fatal("accepted invalid mode")
	}
	if _, _, err := buildHostAgentCommand(gooutside.AgentRequest{Agent: "agy", Prompt: "   "}); err == nil {
		t.Fatal("accepted empty prompt")
	}
}

func TestPeerCanFetchSecrets(t *testing.T) {
	// Unauthenticated LAN peer must be refused.
	if peerCanFetchSecrets(gooutside.PeerInfo{Addr: "192.168.4.99:5555"}) {
		t.Fatal("allowed unauthenticated LAN peer to fetch secrets")
	}
	// Other-user Tailscale peer must be refused.
	if peerCanFetchSecrets(gooutside.PeerInfo{Addr: "100.64.0.9:5555", Tailscale: &gooutside.TailscalePeer{SameUser: false}}) {
		t.Fatal("allowed different-user Tailscale peer to fetch secrets")
	}
	// Ed25519 mTLS client is allowed.
	if !peerCanFetchSecrets(gooutside.PeerInfo{Addr: "192.168.4.99:5555", PubKey: []byte{1, 2, 3}}) {
		t.Fatal("refused mTLS-authenticated peer")
	}
	// Same-user Tailscale peer is allowed.
	if !peerCanFetchSecrets(gooutside.PeerInfo{Addr: "100.64.0.9:5555", Tailscale: &gooutside.TailscalePeer{SameUser: true}}) {
		t.Fatal("refused same-user Tailscale peer")
	}
	// Loopback is allowed.
	if !peerCanFetchSecrets(gooutside.PeerInfo{Addr: "127.0.0.1:5555"}) {
		t.Fatal("refused loopback peer")
	}
}
