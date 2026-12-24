package paint

import (
	"image"
	"image/color"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	"godeep/pkg/web/raster"
)

func TestVideoControls(t *testing.T) {
	cases := []struct {
		name string
		html string
	}{
		{
			name: "block",
			html: `<body style="margin:0;background:#ffffff"><video id="v" controls style="display:block;width:320px;height:180px"></video></body>`,
		},
		{
			name: "inline",
			html: `<body style="margin:0;background:#ffffff"><video id="v" controls width="320" height="180"></video></body>`,
		},
	}

	// Pixels of Chrome's screenshot of such a video.
	empty, bottom := gray(0x33, 255), gray(0, 255)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := dom.ParseString(tc.html)
			if err != nil {
				t.Fatal(err)
			}
			order := 0
			rules := css.Parse(css.UserAgent, css.OriginUA, &order)
			styles := css.Apply(doc, rules)
			root := layout.Layout(doc, styles, nil, skia.NewFonts(), 400)
			img := Paint(root, 400)

			if at := img.NRGBAAt(160, 20); at != empty {
				t.Errorf("the video is %v at the top, want %v", at, empty)
			}
			if at := img.NRGBAAt(160, 178); at != bottom {
				t.Errorf("the video is %v at the bottom, want %v", at, bottom)
			}
			// The play button is dim, as there is nothing to play.
			if at := img.NRGBAAt(24, 132); at.R < 60 || at.R > 110 {
				t.Errorf("the play button is %v", at)
			}
		})
	}
}

func TestVideoLiveFrameOverridesPoster(t *testing.T) {
	doc, err := dom.ParseString(`<body style="margin:0;background:#ffffff"><video id="v" style="display:block;width:120px;height:80px"></video></body>`)
	if err != nil {
		t.Fatal(err)
	}
	vid := doc.ByID("v")
	if vid == nil {
		t.Fatal("missing #v")
	}
	frame := image.NewNRGBA(image.Rect(0, 0, 120, 80))
	liveGreen := color.NRGBA{R: 0x22, G: 0xcc, B: 0x55, A: 255}
	skia.Fill(frame, frame.Bounds(), liveGreen)

	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	styles := css.Apply(doc, rules)
	root := layout.Layout(doc, styles, map[*dom.Node]image.Image{vid: frame}, skia.NewFonts(), 200)
	img := Paint(root, 200)

	if !hasExact(img, liveGreen) {
		t.Fatalf("expected live video frame color %v to be painted", liveGreen)
	}
	if hasExact(img, gray(0x33, 255)) {
		t.Fatalf("did not expect poster dark background when live frame is attached")
	}
}
