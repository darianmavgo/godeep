package devtools

import "testing"

func TestAdScriptAncestry(t *testing.T) {
	like(t, "adancestry", map[string]string{"/": `<!DOCTYPE html><p>a`},
		`Page.getAdScriptAncestry {"frameId":"x"}`)
}
