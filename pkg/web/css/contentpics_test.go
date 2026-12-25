package css

import "testing"

// Pictures in content are parts of it, in their place among the texts.
func TestContentPictures(t *testing.T) {
	for _, c := range []struct {
		in     string
		said   string
		urls   string
		stands bool
	}{
		{`url(a.png)`, `url("a.png")`, "a.png ", true},
		{`url("a)b.png") / "alt"`, `url("a)b.png")`, "a)b.png ", true},
		{`"x" url(a.png) counter(n) URL('b.png')`, `"x" url("a.png") counter(n) url("b.png")`, "a.png b.png ", false},
		{`image-set(url(a.png) 1x, url(b.png) 2x)`, `url("a.png")`, "a.png ", true},
	} {
		parts, ok := contentParts(c.in)
		if !ok {
			t.Errorf("%s isn't known", c.in)
			continue
		}
		st := &Style{ContentParts: parts}
		st.ContentPics = st.contentPics(parts, nil)
		urls := ""
		for _, l := range st.ContentPics {
			urls += l.URL + " "
		}
		if got := contentValue(parts, nil); got != c.said || urls != c.urls || (st.Stands() != nil) != c.stands {
			t.Errorf("%s: %s with %s, alone %v", c.in, got, urls, st.Stands() != nil)
		}
	}
}
