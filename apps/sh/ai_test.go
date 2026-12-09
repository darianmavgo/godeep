package sh

import (
	"strings"
	"testing"

	"godeep/pkg/ai"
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
	for _, name := range []string{"claude", "grok", "antigravity", "gemini", "ai"} {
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
