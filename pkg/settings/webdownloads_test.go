package settings

import (
	"testing"
	"time"

	"godeep/fs/memfs"
)

func TestWebDownloads(t *testing.T) {
	s, ctx := Open(memfs.New("GODEEPDATA")), t.Context()
	if all, err := s.WebDownloads(ctx, 10); err != nil || len(all) != 0 {
		t.Fatal(all, err)
	}
	at := time.Unix(1_800_000_000, 0)
	one := WebDownload{URL: "https://a.test/one", Name: "one.zip", Path: "/Downloads/one.zip", Bytes: 7, Type: "application/zip", From: "https://b.test", Start: at}
	two := WebDownload{URL: "https://a.test/two", Name: "two.zip", Failed: "Network error", Start: at.Add(time.Hour)}
	for _, d := range []WebDownload{one, two} {
		if err := s.WebDownloadPut(ctx, d, d.Start); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.WebDownloads(ctx, 10)
	if err != nil || len(all) != 2 {
		t.Fatal(all, err)
	}
	one.ID, two.ID = all[1].ID, all[0].ID
	if all[0] != two || all[1] != one {
		t.Errorf("got %+v", all)
	}
	if err := s.WebDownloadForget(ctx, one.ID); err != nil {
		t.Fatal(err)
	}
	if all, _ = s.WebDownloads(ctx, 10); len(all) != 1 || all[0] != two {
		t.Errorf("got %+v", all)
	}
	if err := s.WebDownloadForget(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if all, _ = s.WebDownloads(ctx, 10); len(all) != 0 {
		t.Errorf("got %+v", all)
	}
}
