//go:build !godeep

package main

import (
	"encoding/json"
	"testing"
)

func TestSessions(t *testing.T) {
	type bundle struct { // the start of godev's webAccountBundle
		Account  string `json:"account"`
		Provider string `json:"provider"`
	}
	b, err := json.MarshalIndent([]bundle{{"somebody", "google"}}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if noSessions(b) || !hasSessions(append([]byte("image"), b...)) {
		t.Error("a session isn't seen")
	}
	if !noSessions([]byte("[]\n")) || !noSessions(nil) || hasSessions([]byte("image[]\n")) {
		t.Error("a session is seen where none is")
	}
}
