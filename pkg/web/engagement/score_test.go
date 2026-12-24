package engagement

import (
	"context"
	"net/url"
	"testing"
	"time"
)

func TestScore(t *testing.T) {
	ctx, x, now := t.Context(), New(nil), time.Unix(1e9, 0)
	x.now = func() time.Time { return now }
	parse := func(at string) *url.URL { u, _ := url.Parse(at); return u }
	news, tube := parse("https://www.cnn.com/a"), parse("https://www.youtube.com/watch")
	do := func(f func(context.Context, *Index) error) {
		if f != nil {
			if err := f(ctx, x); err != nil {
				t.Fatal(err)
			}
		}
	}
	visit := func(u *url.URL, heard bool) {
		v, _ := (*Visit)(nil).Go(u, nil)
		if heard {
			do(v.Heard())
			do(v.Heard())
		}
		do(v.Leave())
	}
	for i := range 6 {
		if x.High(ctx, news) {
			t.Fatalf("high after %d visits", i)
		}
		visit(news, true)
	}
	if !x.High(ctx, news) || x.own["https://www.cnn.com"].Visits != 6 {
		t.Fatalf("not high after 6 of 20: %+v", x.own)
	}
	for range 24 { // 6 of 30
		visit(news, false)
	}
	if !x.High(ctx, news) {
		t.Error("a high score is to stay until it's under 0.2")
	}
	visit(news, false)
	if x.High(ctx, news) {
		t.Error("0.19 is high")
	}

	if !x.High(ctx, tube) {
		t.Error("a site of the list isn't high for a new user")
	}
	for range minVisits {
		visit(tube, false)
	}
	if x.High(ctx, tube) {
		t.Error("the list counts for one who never plays anything there")
	}
	now = now.Add(keptFor + time.Hour)
	if !x.High(ctx, tube) {
		t.Error("the score is older than it's kept")
	}
}

func TestVisit(t *testing.T) {
	parse := func(at string) *url.URL { u, _ := url.Parse(at); return u }
	a, left := (*Visit)(nil).Go(parse("https://a.test/1"), nil)
	if same, l := a.Go(parse("https://a.test/2"), nil); left != nil || same != a || l != nil {
		t.Fatal("a page of the same site is another visit")
	}
	if b, _ := (*Visit)(nil).Go(parse("https://a.test/3"), a); b != a {
		t.Fatal("a tab opened from it is another visit")
	}
	if a.Leave() != nil {
		t.Fatal("one of two tabs ended it")
	}
	c, left := a.Go(parse("https://b.test/"), nil)
	if c == a || left == nil {
		t.Fatal("the last tab went to another site, and it isn't counted")
	}
	if d, _ := (*Visit)(nil).Go(parse("https://a.test/"), a); d == a {
		t.Fatal("a visit that has ended goes on")
	}
	if n, left := c.Go(parse("about:blank"), nil); n != nil || left == nil {
		t.Fatal("about:blank is a visit")
	}
}
