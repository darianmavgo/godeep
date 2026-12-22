package settings

import (
	"bytes"
	"context"
	"testing"

	"godeep/fs/memfs"
)

func TestImagesPutGetList(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	im := s.Images("omarchy-tokyo-night")
	if _, ok, err := im.Get(ctx, "a.webp"); ok || err != nil {
		t.Fatalf("no database: %v, %v", ok, err)
	}
	data := []byte("RIFF\x00\x01\x00\x00WEBPVP8L\xff")
	if err := im.Put(ctx, Image{Name: "b.webp", MIME: "image/webp", Width: 3840, Height: 2160, Data: data}); err != nil {
		t.Fatal(err)
	}
	if err := im.Put(ctx, Image{Name: "a.webp", Width: 2, Height: 1, Data: data}); err != nil {
		t.Fatal(err)
	}
	if err := im.Put(ctx, Image{Name: "c.txt", Width: 2, Height: 1, Data: []byte("plain text, not a picture")}); err == nil {
		t.Fatal("text stored as a picture")
	}
	for data, mime := range map[string]string{"\x89PNG\r\n\x1a\n....": "image/png", "\xff\xd8\xff\xe0..": "image/jpeg", "RIFF\x00\x00\x00\x00WEBP": "image/webp", "GIF89a": "", "RIF": ""} {
		if got := PictureMIME([]byte(data)); got != mime {
			t.Errorf("PictureMIME(%q) = %q, want %q", data, got, mime)
		}
	}
	if err := s.Images("other").Put(ctx, Image{Name: "b.webp", Width: 1, Height: 1, Data: data}); err != nil {
		t.Fatal(err)
	}
	nss, err := s.ImageNamespaces(ctx)
	if err != nil || len(nss) != 2 || nss[0] != "omarchy-tokyo-night" || nss[1] != "other" {
		t.Fatalf("ImageNamespaces: %v %v", nss, err)
	}
	img, ok, err := im.Get(ctx, "b.webp")
	if err != nil || !ok || !bytes.Equal(img.Data, data) || img.Width != 3840 || img.Height != 2160 || img.MIME != "image/webp" || img.Size != int64(len(data)) {
		t.Fatalf("get: %+v %v %v", img, ok, err)
	}
	list, err := im.List(ctx)
	if err != nil || len(list) != 2 || list[0].Name != "a.webp" || list[1].Name != "b.webp" || list[0].Data != nil || list[0].MIME != "image/webp" {
		t.Fatalf("list: %+v %v", list, err)
	}
	if err := im.Put(ctx, Image{Name: "x"}); err == nil {
		t.Fatal("empty data stored")
	}
	if err := im.Delete(ctx, "a.webp"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := im.Get(ctx, "a.webp"); ok {
		t.Fatal("deleted image still there")
	}
	if err := im.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if list, _ := im.List(ctx); len(list) != 0 {
		t.Fatalf("cleared: %+v", list)
	}
	if _, ok, _ := s.Images("other").Get(ctx, "b.webp"); !ok {
		t.Fatal("clear reached another namespace")
	}
}

func TestDesktopStylesView(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.Put(ctx, DesktopStyles, "omarchy-tokyo-night", StyleSheet{GSS: "@name \"x\";", Source: "omarchy", Theme: "tokyo-night"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, DesktopStyle, "current", "omarchy-tokyo-night"); err != nil {
		t.Fatal(err)
	}
	if err := s.Images("omarchy-tokyo-night").Put(ctx, Image{Name: "a.webp", Width: 1, Height: 1, Data: []byte("RIFF\x00\x00\x00\x00WEBP")}); err != nil {
		t.Fatal(err)
	}
	res, err := s.Query(ctx, "SELECT name, source, theme, current, images FROM desktop_styles", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 {
		t.Fatalf("rows: %v", res.Rows)
	}
	want := []string{"omarchy-tokyo-night", "omarchy", "tokyo-night", "1", "1"}
	for i, w := range want {
		if res.Rows[0][i] != w {
			t.Fatalf("row %v, want %v", res.Rows[0], want)
		}
	}
}
