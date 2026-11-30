package fdt

import "testing"

func TestHasArg(t *testing.T) {
	for _, c := range []struct {
		args, word string
		want       bool
	}{
		{"godeep.native godeep.smp", "godeep.smp", true},
		{"  godeep.smp\t", "godeep.smp", true},
		{"godeep.smpx", "godeep.smp", false},
		{"", "godeep.smp", false},
		{"chosen=godeep.smp", "godeep.smp", false},
	} {
		if got := HasArg(c.args, c.word); got != c.want {
			t.Errorf("HasArg(%q, %q) = %v", c.args, c.word, got)
		}
	}
}

func TestBootargs(t *testing.T) {
	var b Builder
	b.Begin("")
	b.Begin("chosen")
	b.PropStrings("bootargs", "godeep.native godeep.nonet")
	b.End()
	b.End()
	blob, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	root, err := Parse(blob)
	if err != nil {
		t.Fatal(err)
	}
	if got := Bootargs(root); got != "godeep.native godeep.nonet" {
		t.Fatalf("Bootargs = %q", got)
	}
	if Bootargs(nil) != "" {
		t.Fatal("Bootargs(nil) not empty")
	}
}

func TestArgValue(t *testing.T) {
	if got := ArgValue("godeep.native godeep.debughost=192.168.1.10:5642", "godeep.debughost"); got != "192.168.1.10:5642" {
		t.Fatalf("ArgValue = %q", got)
	}
	if got := ArgValue("godeep.native", "godeep.debughost"); got != "" {
		t.Fatalf("ArgValue missing = %q", got)
	}
}
