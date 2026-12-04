//go:build !godeep

package hosted

import (
	"reflect"
	"testing"
)

func TestSplitTerse(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{`home:5e34-aa:802-11-wireless:yes`, []string{"home", "5e34-aa", "802-11-wireless", "yes"}},
		{`a\:b:u:802-11-wireless:no`, []string{"a:b", "u", "802-11-wireless", "no"}},
		{`back\\slash::x:`, []string{`back\slash`, "", "x", ""}},
		{``, []string{""}},
		{`trailing\`, []string{`trailing\`}},
	} {
		if got := SplitTerse(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("SplitTerse(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestUnescapeTerse(t *testing.T) {
	for in, want := range map[string]string{
		`pass\:word`:  "pass:word",
		`a\\b`:        `a\b`,
		`a\\\:b`:      `a\:b`,
		`plain`:       "plain",
		`AA\:BB\:CC`:  "AA:BB:CC",
		`ends with \`: `ends with \`,
	} {
		if got := UnescapeTerse(in); got != want {
			t.Errorf("UnescapeTerse(%q) = %q, want %q", in, got, want)
		}
	}
}
