package sh

import "testing"

func TestDmesgFilter(t *testing.T) {
	log := []byte("a dcp 1\nb\nc dcp 2\nd dcp 3\ne")
	for _, c := range []struct {
		word  string
		limit int
		want  string
	}{
		{"", 0, string(log)},
		{"dcp", 0, "a dcp 1\nc dcp 2\nd dcp 3\n"},
		{"dcp", 2, "a dcp 1\nc dcp 2\n"},
		{"", 2, "a dcp 1\nb\n"},
		{"e", 0, "e"},
		{"zzz", 0, ""},
	} {
		if got := string(dmesgFilter(log, c.word, c.limit)); got != c.want {
			t.Errorf("dmesgFilter(%q, %d) = %q, want %q", c.word, c.limit, got, c.want)
		}
	}
}

func TestDmesgArgs(t *testing.T) {
	f, w, n, err := dmesgArgs([]string{"-n", "5", "dcp"})
	if err != nil || f || w != "dcp" || n != 5 {
		t.Fatalf("got %v %q %d %v", f, w, n, err)
	}
	if f, w, _, err := dmesgArgs([]string{"-f", "iomfb"}); err != nil || !f || w != "iomfb" {
		t.Fatalf("got %v %q %v", f, w, err)
	}
	for _, bad := range [][]string{{"-n"}, {"-n", "0"}, {"-x"}, {"a", "b"}} {
		if _, _, _, err := dmesgArgs(bad); err == nil {
			t.Errorf("dmesgArgs(%q): no error", bad)
		}
	}
}
