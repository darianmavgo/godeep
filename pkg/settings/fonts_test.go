package settings

import (
	"bytes"
	"context"
	"testing"

	"godeep/fs/memfs"
)

func TestFontsPutGetList(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	fs := s.Fonts("omarchy-tokyo-night")
	if _, ok, err := fs.Get(ctx, "regular"); ok || err != nil {
		t.Fatalf("no database: %v, %v", ok, err)
	}
	data := []byte("\x00\x01\x00\x00ttf")
	for _, st := range []string{"regular", "bold"} {
		if err := fs.Put(ctx, Font{Style: st, Family: "JetBrainsMono Nerd Font", Data: append(data, st...)}); err != nil {
			t.Fatal(err)
		}
	}
	f, ok, err := fs.Get(ctx, "bold")
	if err != nil || !ok || !bytes.Equal(f.Data, append(data, "bold"...)) || f.Family != "JetBrainsMono Nerd Font" {
		t.Fatalf("get: %+v %v %v", f, ok, err)
	}
	list, err := fs.List(ctx)
	if err != nil || len(list) != 2 || list[0].Style != "bold" || list[0].Data != nil {
		t.Fatalf("list: %+v %v", list, err)
	}
	if err := fs.Put(ctx, Font{Style: "regular"}); err == nil {
		t.Fatal("empty data stored")
	}
	res, err := s.Query(ctx, "SELECT family, styles FROM fonts_usage", false)
	if err != nil || len(res.Rows) != 1 || res.Rows[0][0] != "JetBrainsMono Nerd Font" {
		t.Fatalf("fonts_usage: %v %v", res.Rows, err)
	}
	if err := fs.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if list, _ := fs.List(ctx); len(list) != 0 {
		t.Fatalf("cleared: %+v", list)
	}
}

func TestFontNamespacesOrder(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.Fonts("older").Put(ctx, Font{Style: "regular", Family: "Mono A", Data: []byte("aaaa")}); err != nil {
		t.Fatal(err)
	}
	if err := s.Fonts("newer").Put(ctx, Font{Style: "regular", Family: "Mono B", Data: []byte("bbbb")}); err != nil {
		t.Fatal(err)
	}
	nss, err := s.FontNamespaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(nss) != 2 || nss[0] != "newer" || nss[1] != "older" {
		t.Fatalf("FontNamespaces = %v, want [newer older]", nss)
	}
}
