package content

import (
	"context"
	"testing"
)

// The files that Chrome takes in a window of 1000 by 600.
func TestPictureFile(t *testing.T) {
	for html, want := range map[string]string{
		`<img src=a.png>`:                                                                           "a.png",
		`<img srcset="b.png 2x" src=a.png>`:                                                         "a.png",
		`<img srcset="b.png, c.png 2x" src=a.png>`:                                                  "b.png",
		`<img srcset="b.png 0.5x, c.png 2x">`:                                                       "c.png",
		`<img srcset="s.png 300w, m.png 900w, l.png 1600w">`:                                        "l.png",
		`<img srcset="s.png 300w, m.png 900w" src=a.png>`:                                           "m.png",
		`<img srcset="s.png 300w, m.png 900w" sizes=250px>`:                                         "s.png",
		`<img srcset="s.png 300w, m.png 900w" sizes="(max-width:500px) 100vw, calc(50vw - 100px)">`: "m.png",
		`<img srcset="s.png 300w, m.png 900w" sizes="(min-width:500px) 30vw, 100vw">`:               "s.png",
		`<img srcset="x,y.png 1x,z.png 2x">`:                                                        "x,y.png",
		`<img srcset="b.png huge, c.png 1x">`:                                                       "c.png",
		`<picture><source srcset=n.png media="(max-width:900px)"><source srcset=w.png media="(max-width:1200px)"><img src=a.png></picture>`: "w.png",
		`<picture><source srcset=j.jxl type="image/jxl"><source srcset=v.avif type="image/avif"><img src=a.png></picture>`:                  "v.avif",
		`<picture><source media=print srcset=p.png><img src=a.png></picture>`:                                                               "a.png",
		`<picture><img src=a.png><source srcset=late.png></picture>`:                                                                        "a.png",
	} {
		p, err := LoadHTMLWithOptions(context.Background(), "https://spa.test/", html, Options{ViewportWidth: 1000, ViewportHeight: 600})
		if err != nil {
			t.Fatal(err)
		}
		if got := p.imageSrc(p.Doc.First("img")); got != want {
			t.Errorf("%s: %s, want %s", html, got, want)
		}
		p.Close()
	}
}

func TestPictureSizeByDensity(t *testing.T) {
	const wide = `data:image/svg+xml,%3Csvg%20xmlns='http://www.w3.org/2000/svg'%20width='400'%20height='200'/%3E`
	p, err := LoadHTMLWithOptions(context.Background(), "https://spa.test/", `<!doctype html><body><img id=i sizes=100px srcset="`+wide+` 400w">`, Options{ViewportWidth: 1000, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got, err := p.EvalV8(context.Background(), `i.naturalWidth+" "+i.getBoundingClientRect().width+" "+i.getBoundingClientRect().height+" "+i.complete+" "+i.currentSrc.slice(0,5)`); err != nil || got != "100 100 50 true data:" {
		t.Errorf("%q %v", got, err)
	}
}
