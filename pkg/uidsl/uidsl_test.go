package uidsl

import (
	"testing"

	swiftui "godeep/swiftui/template"
)

func TestExpandValidSwiftUI(t *testing.T) {
	cases := []string{
		`h1 "Hello"; gauge "CPU" 72 green; btn "Run" run_btn`,
		`panel "Monitor" 300x180; gauge "RAM" 64 blue; progress "Sync" 0.8; end; badge "7"`,
		`alert "Done" "Build succeeded"`,
		`VStack { Text("raw passthrough") }`,
	}
	for _, c := range cases {
		out := Expand(c)
		if _, err := swiftui.ParseDoc(out); err != nil {
			t.Fatalf("Expand(%q) produced unparseable SwiftUI: %v\n%s", c, err, out)
		}
	}
}
