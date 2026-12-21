package youtube

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"godeep/pkg/aac"
	"godeep/pkg/mp4"
)

func TestParseVideoID(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
		url  bool
	}{
		{"jNQXAC9IVRw", "jNQXAC9IVRw", true, false},
		{"aqz-KE-bpKQ", "aqz-KE-bpKQ", true, false},
		{"https://www.youtube.com/watch?v=jNQXAC9IVRw", "jNQXAC9IVRw", true, true},
		{"https://m.youtube.com/watch?v=aqz-KE-bpKQ&t=12s", "aqz-KE-bpKQ", true, true},
		{"https://youtu.be/jNQXAC9IVRw?si=abc", "jNQXAC9IVRw", true, true},
		{"https://www.youtube.com/shorts/jNQXAC9IVRw", "jNQXAC9IVRw", true, true},
		{"https://www.youtube.com/embed/aqz-KE-bpKQ", "aqz-KE-bpKQ", true, true},
		{"youtube.com/watch?v=jNQXAC9IVRw", "jNQXAC9IVRw", true, true},
		{"https://www.youtube.com/", "", false, false},
		{"https://www.youtube.com/results?search_query=cats", "", false, false},
		{"big buck bunny", "", false, false},
	}
	for _, tc := range cases {
		got, ok := ParseVideoID(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("ParseVideoID(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
		if isURL := IsYouTubeVideoURL(tc.in); isURL != tc.url {
			t.Errorf("IsYouTubeVideoURL(%q) = %v, want %v", tc.in, isURL, tc.url)
		}
	}
}

func TestLiveResolveAndMux(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping live YouTube test in -short mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	client := NewClient(&http.Client{Timeout: 30 * time.Second})

	// 1. Resolve "Me at the zoo" (jNQXAC9IVRw) and verify live MP4 download + mux.
	v, err := client.Resolve(ctx, "jNQXAC9IVRw", 1080)
	if err != nil {
		t.Fatalf("Resolve(jNQXAC9IVRw): %v", err)
	}
	t.Logf("Resolved %s (%s): client=%s video=%dx%d@%dfps audio=%v",
		v.ID, v.Title, v.ClientName, v.PrimaryVideo().Width, v.PrimaryVideo().Height, v.PrimaryVideo().FPS, v.Audio != nil)

	// Verify the direct video stream URL returns HTTP 200/206 with an MP4 ftyp header.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.PrimaryVideo().URL+"&range=0-31", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", v.UserAgent)
	resp, err := client.HTTP.Do(req)
	if err != nil {
		t.Fatalf("fetch ftyp header: %v", err)
	}
	hdr, _ := io.ReadAll(io.LimitReader(resp.Body, 32))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("stream HTTP status = %d, want 200/206", resp.StatusCode)
	}
	if len(hdr) < 8 || string(hdr[4:8]) != "ftyp" {
		t.Fatalf("first bytes %q do not contain MP4 ftyp box", hdr)
	}

	// Download full video+audio and mux into a standard fast-start MP4.
	var muxed bytes.Buffer
	if err := client.DownloadMP4(ctx, v, &muxed, nil); err != nil {
		t.Fatalf("DownloadMP4(jNQXAC9IVRw): %v", err)
	}
	t.Logf("Muxed MP4 size: %d bytes", muxed.Len())

	// Parse the muxed MP4 with pkg/mp4 (the exact path apps/sh/video.go uses).
	mf, err := mp4.Open(bytes.NewReader(muxed.Bytes()), int64(muxed.Len()))
	if err != nil {
		t.Fatalf("mp4.Open(muxed): %v", err)
	}
	var vidTrack, audTrack *mp4.Track
	for _, tr := range mf.Tracks {
		switch tr.Kind {
		case "vide":
			vidTrack = tr
		case "soun":
			audTrack = tr
		}
	}
	if vidTrack == nil || len(vidTrack.Samples) == 0 {
		t.Fatal("muxed MP4 has no video track/samples")
	}
	if vidTrack.Codec != "avc1" {
		t.Fatalf("video codec = %q, want avc1", vidTrack.Codec)
	}
	if sets, lengths, err := vidTrack.AnnexB(); err != nil || len(sets) == 0 || lengths == 0 {
		t.Fatalf("AnnexB failed: sets=%d lengths=%d err=%v", len(sets), lengths, err)
	}
	if audTrack == nil || len(audTrack.Samples) == 0 {
		t.Fatal("muxed MP4 has no audio track/samples")
	}
	if audTrack.Codec != "mp4a" {
		t.Fatalf("audio codec = %q, want mp4a", audTrack.Codec)
	}
	if _, err := aac.NewDecoder(audTrack.Config); err != nil {
		t.Fatalf("aac.NewDecoder(Config): %v", err)
	}
	t.Logf("Verified muxed MP4: video=%s %dx%d (%d samples), audio=%s %dHz %dch (%d samples), dur=%v",
		vidTrack.Codec, vidTrack.Width, vidTrack.Height, len(vidTrack.Samples),
		audTrack.Codec, audTrack.Rate, audTrack.Channels, len(audTrack.Samples), mf.Duration)

	// 2. Also verify 1080p60 resolution on Big Buck Bunny (aqz-KE-bpKQ).
	bbb, err := client.Resolve(ctx, "aqz-KE-bpKQ", 1080)
	if err != nil {
		t.Fatalf("Resolve(aqz-KE-bpKQ): %v", err)
	}
	t.Logf("Resolved %s (%s): client=%s video=%dx%d@%dfps (%d bytes) audio=%v",
		bbb.ID, bbb.Title, bbb.ClientName, bbb.PrimaryVideo().Width, bbb.PrimaryVideo().Height, bbb.PrimaryVideo().FPS, bbb.PrimaryVideo().ContentLength, bbb.Audio != nil)
	if bbb.PrimaryVideo().Height < 720 {
		t.Fatalf("expected >=720p for aqz-KE-bpKQ, got %dp", bbb.PrimaryVideo().Height)
	}

	// 3. Verify live YouTube search.
	results, err := client.Search(ctx, "Big Buck Bunny 60fps", 3)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	t.Logf("Search returned %d results; top=%s (%s)", len(results), results[0].ID, results[0].Title)
}
