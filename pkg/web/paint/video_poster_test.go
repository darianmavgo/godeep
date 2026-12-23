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

func TestVideoPosterAndPlayBadge(t *testing.T) {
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

	posterDark := color.NRGBA{R: 18, G: 22, B: 30, A: 255}
	playWhite := color.NRGBA{R: 248, G: 250, B: 255, A: 255}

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

			if !hasExact(img, posterDark) {
				t.Fatalf("expected dark video poster pixel %v in painted output", posterDark)
			}
			// Center of the 320x180 video (around 160, 90) should contain the white play triangle.
			foundWhite := false
			for y := 75; y <= 105 && !foundWhite; y++ {
				for x := 145; x <= 175; x++ {
					if img.NRGBAAt(x, y) == playWhite {
						foundWhite = true
						break
					}
				}
			}
			if !foundWhite {
				t.Fatalf("expected centered white play triangle pixel %v near (160,90)", playWhite)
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
	if hasExact(img, color.NRGBA{R: 18, G: 22, B: 30, A: 255}) {
		t.Fatalf("did not expect poster dark background when live frame is attached")
	}
}
