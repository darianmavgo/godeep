package wm

import "testing"

func TestBuiltinDocs(t *testing.T) {
	for _, name := range DocNames() {
		if _, err := Doc(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(DocNames()) == 0 {
		t.Fatal("no built-in documents")
	}
}
