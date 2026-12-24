package osvault

import (
	"bytes"
	"crypto/rand"
	"testing"
)

// Of the system that the test runs on.
func TestWrap(t *testing.T) {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	w, err := Wrap(key)
	if err != nil {
		t.Fatal(err)
	}
	if Kind() != None && bytes.Contains(w, key) {
		t.Error("the key can be read")
	}
	got, err := Unwrap(Kind(), w)
	if err != nil || !bytes.Equal(got, key) {
		t.Error("it doesn't come back:", err)
	}
	if _, err := Unwrap("another system", w); err == nil {
		t.Error("a key of another system can be used")
	}
	if Kind() != None {
		w[len(w)/2] ^= 1
		if _, err := Unwrap(Kind(), w); err == nil {
			t.Error("a changed key can be used")
		}
	}
}
