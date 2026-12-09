package sh

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"godeep/kernel/cap"
)

func TestPbcopyPbpasteLocalClipboard(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clip := &cap.MemClipboard{}
	env := Env{
		Clipboard: clip,
		In:        strings.NewReader("copied text\n"),
	}
	if err := pbcopyCmd(ctx, env, nil, nil); err != nil {
		t.Fatalf("pbcopyCmd: %v", err)
	}

	var out bytes.Buffer
	env.In = nil
	env.Out = &out
	if err := pbpasteCmd(ctx, env, nil, nil); err != nil {
		t.Fatalf("pbpasteCmd: %v", err)
	}
	if out.String() != "copied text\n" {
		t.Fatalf("pbpaste got %q, want %q", out.String(), "copied text\n")
	}
}
