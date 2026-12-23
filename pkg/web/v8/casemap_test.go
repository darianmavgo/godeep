package v8

import "testing"

func TestCaseOfLanguages(t *testing.T) {
	for _, c := range [][3]string{
		{"el", "Μαΐου, τρόλεϊ", "ΜΑΪΟΥ, ΤΡΟΛΕΪ"},
		{"el", "ρωμέικα", "ΡΩΜΕΪΚΑ"},
		{"el", "Το ένα ή το άλλο.", "ΤΟ ΕΝΑ Ή ΤΟ ΑΛΛΟ."},
		{"el", "α\u0301ο\u0301υ\u0301ω\u0301", "ΑΟΥ\u0308Ω"},
		{"el", "άόύώ", "ΑΟΫΩ"},
		{"el", "ᾳ ᾴ ὅς ß", "ΑΙ ΑΙ ΟΣ SS"},
		{"lt", "i\u0307\u0301 j\u0307\u0303 į", "I\u0301 J\u0303 Į"},
		{"tr", "ıi", "Iİ"},
		{"en", "ά", "Ά"},
	} {
		if s := upperIn(c[0], c[1]); s != c[2] {
			t.Errorf("%s: %q: %q, not %q", c[0], c[1], s, c[2])
		}
	}
	for _, c := range [][3]string{
		{"lt", "I\u0301 J\u0303 Į\u0301 Ì I", "i\u0307\u0301 j\u0307\u0303 į\u0307\u0301 i\u0307\u0300 i"},
		{"tr", "Iİ I\u0307", "ıi i"},
		{"el", "ΣΑΣ", "σας"},
	} {
		if s := lowerIn(c[0], c[1]); s != c[2] {
			t.Errorf("%s: %q: %q, not %q", c[0], c[1], s, c[2])
		}
	}
}
