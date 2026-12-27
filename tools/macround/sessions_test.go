//go:build !godeep

package main

import (
	"encoding/json"
	"testing"
)

func TestSignIns(t *testing.T) {
	type bundle struct { // the start of godev's webAccountBundle
		Account  string `json:"account"`
		Provider string `json:"provider"`
	}
	for _, v := range []any{
		[]bundle{{"somebody", "google"}},
		map[string]map[string]any{"claude": {"accessToken": "x"}},
		map[string]map[string]any{"grok": {"key": "x"}},
		map[string]map[string]any{"XAI_API_KEY": {"value": "x"}},
	} {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if noSignIns(b) || !hasSignIns(append([]byte("image"), b...)) {
			t.Errorf("not seen: %s", b)
		}
	}
	for _, s := range []string{"", "[]\n", "{}\n", "null"} {
		if !noSignIns([]byte(s)) || hasSignIns([]byte("image"+s)) {
			t.Errorf("a sign-in is seen in %q", s)
		}
	}
}
