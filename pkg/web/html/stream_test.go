package html

import (
	"math/rand"
	"strings"
	"testing"
)

var streamDocs = []string{
	`<!doctype html><html lang=en><head><title>a &amp; b</title><style>p > b { }</style></head><body class=x><p>one<p>two &lt; three &notin; &unknown; &am</body></html> `,
	`<ul><li>a<li>b</ul><b id=x>bold<p>in</b> not</p><table><tr><td>1<div>foster</table>after`,
	`<script>if (a </b && "<\/script>") {} // </scrip</script><textarea>
 x </textare </textarea><svg><title>t</title><![CDATA[ < ]]><path d="M0 0"/></svg><!-- c - -- --><!---->x<?php ?>`,
	`<pre>
line</pre><template><p>in</template><select><option>a<option>b</select></ >&#65;&#x42;</br></p>text < 5 </ x`,
	`<table>  <tbody> x <tr><p>y</table><a href="1">one<a href='2'>two</a><plaintext>rest</plaintext>`,
	"a\r\nb\rc<br/>é日本\x00語<math><mi>x</mi></math>",
	``,
	`<`,
}

// A document that comes in parts is the one it is as a whole.
func TestStreamAsWhole(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i, src := range streamDocs {
		whole, err := Parse(strings.NewReader(src))
		if err != nil {
			t.Fatal(err)
		}
		var want strings.Builder
		_ = Render(&want, whole)
		for try := range 200 {
			s := NewStream(true)
			for rest := src; rest != ""; {
				n := 1 // each byte, then parts of any size
				if try > 0 {
					n = 1 + r.Intn(len(rest))
				}
				if err := s.Write(rest[:n], false); err != nil {
					t.Fatal(err)
				}
				rest = rest[n:]
			}
			if err := s.Write("", true); err != nil {
				t.Fatal(err)
			}
			var got strings.Builder
			_ = Render(&got, s.Doc())
			if got.String() != want.String() {
				t.Fatalf("document %d:\n got %s\nwant %s", i, got.String(), want.String())
			}
		}
	}
}

func FuzzStream(f *testing.F) {
	for _, d := range streamDocs {
		f.Add(d, 7)
	}
	f.Fuzz(func(t *testing.T, src string, size int) {
		size = min(max(size, 1), 1000)
		whole, werr := Parse(strings.NewReader(src))
		s := NewStream(true)
		var err error
		for rest := src; rest != "" && err == nil; {
			n := min(size, len(rest))
			err = s.Write(rest[:n], false)
			rest = rest[n:]
		}
		if err == nil {
			err = s.Write("", true)
		}
		if (err == nil) != (werr == nil) {
			t.Fatalf("in parts: %v, whole: %v", err, werr)
		}
		if err != nil {
			return
		}
		var a, b strings.Builder
		_ = Render(&a, whole)
		_ = Render(&b, s.Doc())
		if a.String() != b.String() {
			t.Fatalf("in parts of %d of %q:\n got %q\nwant %q", size, src, b.String(), a.String())
		}
	})
}
