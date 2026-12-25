package content

import "testing"

// In quirks mode the body stands for the window, unless it is scrolled itself; the
// root element stays where it is. As Chromium 162 has it.
func TestQuirksScrolling(t *testing.T) {
	p := loadHTML(t, `<html><style>body{margin:0;border:solid;border-width:10px 0 0 20px}</style><body><div style="width:3000px;height:4000px"></div></body>`)
	evals(t, p, [][2]string{
		{`document.compatMode`, "BackCompat"},
		{`document.scrollingElement === document.body`, "true"},
		{`document.documentElement.scroll(50, 60); [scrollX, scrollY, document.documentElement.scrollTop, document.body.scrollTop].join()`, "0,0,0,0"},
		{`document.documentElement.scrollTop = 70; [scrollY, document.documentElement.scrollTop].join()`, "0,0"},
		{`document.body.scroll(90, 100); [scrollX, scrollY, document.body.scrollLeft, document.body.scrollTop, document.documentElement.scrollTop].join()`, "90,100,90,100,0"},
		{`document.body.scrollBy(10, 20); [document.body.scrollLeft, document.body.scrollTop].join()`, "100,120"},
		{`document.body.scrollTop = 110; scrollY`, "110"},
		{`[document.body.scrollWidth, document.body.scrollHeight].join()`, "3020,4010"},
		{`document.body.clientWidth === innerWidth && document.body.clientHeight === innerHeight`, "true"},
		{`document.documentElement.clientHeight`, "4010"},
		{`document.body.style.overflow = "scroll"; document.scrollingElement === document.body`, "true"},
		{`document.documentElement.style.overflow = "scroll"; document.scrollingElement`, "null"},
		{`new DOMParser().parseFromString("<body>", "text/html").scrollingElement.localName`, "body"},
	})
	p = loadHTML(t, `<!doctype html><body><div style="height:4000px"></div></body>`)
	evals(t, p, [][2]string{
		{`document.scrollingElement === document.documentElement`, "true"},
		{`document.body.scrollTop = 50; scrollY`, "0"},
		{`document.documentElement.scrollTop = 50; scrollY`, "50"},
	})
}
