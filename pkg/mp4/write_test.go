package mp4

import (
	"bytes"
	"testing"
	"time"
)

// A film taken apart and written again has the same samples at the same
// times, with the index in front. clip.mp4 has B pictures, which Writer
// doesn't; its pictures go in by decoding order.
func TestWriter(t *testing.T) {
	b := read(t, "clip.mp4")
	from := bytes.NewReader(b)
	f, err := Open(from, int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	v, a := f.Tracks[0], f.Tracks[1]
	sets, lengths, err := v.AnnexB()
	if err != nil {
		t.Fatal(err)
	}
	w := NewWriter(v.Width, v.Height)
	w.Sound(a.Config, a.Rate, a.Channels, 1024)
	at := func(i int) time.Duration {
		return time.Duration(i)*time.Second/30 + time.Duration(i%3)*time.Millisecond
	}
	for i := range v.Samples {
		s, err := v.Read(from, i, nil)
		if err != nil {
			t.Fatal(err)
		}
		var head []byte
		if i == 0 {
			head = append(head, sets...)
		}
		if s, err = StartCodes(head, s, lengths); err == nil {
			err = w.Picture(s, at(i))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := range a.Samples {
		s, err := a.Read(from, i, nil)
		if err != nil {
			t.Fatal(err)
		}
		w.Frame(s)
	}
	var out bytes.Buffer
	if n, err := w.WriteTo(&out); err != nil || n != int64(out.Len()) {
		t.Fatal(n, out.Len(), err)
	}
	if i, j := bytes.Index(out.Bytes(), []byte("moov")), bytes.Index(out.Bytes(), []byte("mdat")); i < 0 || j < i {
		t.Errorf("the index is at %d, the samples at %d", i, j)
	}
	r := bytes.NewReader(out.Bytes())
	g, err := Open(r, int64(out.Len()))
	if err != nil || len(g.Tracks) != 2 {
		t.Fatal(g, err)
	}
	if d := g.Duration - w.Duration(); d < 0 || d > time.Millisecond {
		t.Errorf("%v long, written as %v", w.Duration(), g.Duration)
	}
	v2, a2 := g.Tracks[0], g.Tracks[1]
	if v2.Codec != "avc1" || v2.Width != v.Width || v2.Height != v.Height || a2.Codec != "mp4a" || a2.Rate != a.Rate || a2.Channels != a.Channels || !bytes.Equal(a2.Config, a.Config) {
		t.Errorf("%+v %+v", v2, a2)
	}
	if s2, n, err := v2.AnnexB(); err != nil || n != 4 || !bytes.Equal(s2, sets) {
		t.Error("other parameter sets", n, err)
	}
	for k, pair := range [2][2]*Track{{v, v2}, {a, a2}} {
		if len(pair[0].Samples) != len(pair[1].Samples) {
			t.Fatal(len(pair[0].Samples), len(pair[1].Samples))
		}
		for i := range pair[0].Samples {
			x, err := pair[0].Read(from, i, nil)
			y, err2 := pair[1].Read(r, i, nil)
			if err != nil || err2 != nil || !bytes.Equal(x, y) && k == 1 {
				t.Fatalf("track %d, sample %d differs: %v %v", k, i, err, err2)
			}
			if s := pair[1].Samples[i]; k == 0 && (s.Key != v.Samples[i].Key || (s.Show-at(i)).Abs() > 20*time.Microsecond) {
				t.Errorf("picture %d: %+v, wanted %v", i, s, at(i))
			}
		}
	}
	if err := w.Picture([]byte{0, 0, 1, 0x41, 1}, 0); err == nil {
		t.Error("took a picture from before the last")
	}
}

func TestHEVCWriteRead(t *testing.T) {
	vps := []byte{0x40, 0x01, 0x0c, 0x01, 0xff, 0xff, 0x01, 0x60, 0x00, 0x00, 0x03, 0x00, 0x90, 0x00, 0x00, 0x78}
	sps := []byte{0x42, 0x01, 0x01, 0x01, 0x60, 0x00, 0x00, 0x03, 0x00, 0x90, 0x00, 0x00, 0x03, 0x00, 0x78}
	pps := []byte{0x44, 0x01, 0xc1, 0x73, 0xd1, 0x89}
	idr := []byte{0x26, 0x01, 0xaf, 0x01, 0x02}
	trail := []byte{0x02, 0x01, 0xd0, 0x03}

	annex := func(nals ...[]byte) []byte {
		var out []byte
		for _, n := range nals {
			out = append(out, 0, 0, 0, 1)
			out = append(out, n...)
		}
		return out
	}

	w := NewHEVCWriter(1280, 720)
	if err := w.Picture(annex(vps, sps, pps, idr), 0); err != nil {
		t.Fatal(err)
	}
	if err := w.Picture(annex(trail), 33*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if n, err := w.WriteTo(&out); err != nil || n != int64(out.Len()) {
		t.Fatal(n, out.Len(), err)
	}
	f, err := Open(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil || len(f.Tracks) != 1 {
		t.Fatal(f, err)
	}
	tr := f.Tracks[0]
	if tr.Codec != "hvc1" || tr.Width != 1280 || tr.Height != 720 {
		t.Fatalf("track = %+v", tr)
	}
	sets, lengths, err := tr.AnnexB()
	if err != nil || lengths != 4 {
		t.Fatalf("AnnexB: lengths=%d err=%v", lengths, err)
	}
	wantSets := annex(vps, sps, pps)
	if !bytes.Equal(sets, wantSets) {
		t.Fatalf("AnnexB sets mismatch:\ngot  %x\nwant %x", sets, wantSets)
	}
	if len(tr.Samples) != 2 || !tr.Samples[0].Key || tr.Samples[1].Key {
		t.Fatalf("unexpected samples: %+v", tr.Samples)
	}
}
