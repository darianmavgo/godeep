package youtube

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/aac"
	"github.com/darianmavgo/puremedia/mp4"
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

// live skips a test that contacts YouTube unless it is asked for: YouTube takes
// many automatic requests from one address for a bot.
func live(t *testing.T) {
	t.Helper()
	if os.Getenv("YOUTUBE_LIVE") != "1" {
		t.Skip("set YOUTUBE_LIVE=1 to contact YouTube")
	}
}

func TestLiveResolveAndMux(t *testing.T) {
	live(t)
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

func TestLiveLongStreamPast12MiBAndSample(t *testing.T) {
	live(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	client := NewClient(&http.Client{Timeout: 30 * time.Second})

	// 1. Resolve Big Buck Bunny 60fps (aqz-KE-bpKQ) at 720p (~152.6 MiB) and
	// download >24 MiB (12+ consecutive 2 MiB chunks) past the old 12 MiB 403 cutoff.
	v, err := client.Resolve(ctx, "aqz-KE-bpKQ", 720)
	if err != nil {
		t.Fatalf("Resolve(aqz-KE-bpKQ, 720): %v", err)
	}
	pv := v.PrimaryVideo()
	t.Logf("Resolved %s (%s): client=%s %dx%d@%dfps len=%d",
		v.ID, v.Title, v.ClientName, pv.Width, pv.Height, pv.FPS, pv.ContentLength)
	if pv.ContentLength < 24<<20 {
		t.Fatalf("expected >=24 MiB stream for aqz-KE-bpKQ 720p, got %d", pv.ContentLength)
	}

	const wantBytes = int64(24 << 20)
	dlCtx, dlCancel := context.WithCancel(ctx)
	defer dlCancel()
	n, err := client.DownloadStream(dlCtx, pv, v.UserAgent, io.Discard, func(done, _ int64) {
		if done >= wantBytes {
			dlCancel()
		}
	})
	if err != nil && dlCtx.Err() == nil {
		t.Fatalf("DownloadStream failed at %d bytes: %v", n, err)
	}
	if n < wantBytes {
		t.Fatalf("downloaded %d bytes, want >= %d", n, wantBytes)
	}
	t.Logf("Streamed %.1f MiB continuously from %s via %s (past 12 MiB cutoff)", float64(n)/(1<<20), v.ID, v.ClientName)

	// 2. Verify SampleMP4URL downloads cleanly and parses as H.264 + AAC MP4.
	var sampleBuf bytes.Buffer
	sn, err := client.DownloadStream(ctx, &Stream{URL: SampleMP4URL}, "godeep/youtube", &sampleBuf, nil)
	if err != nil {
		t.Fatalf("DownloadStream(SampleMP4URL): %v", err)
	}
	mf, err := mp4.Open(bytes.NewReader(sampleBuf.Bytes()), int64(sampleBuf.Len()))
	if err != nil {
		t.Fatalf("mp4.Open(sample): %v", err)
	}
	var hasVid, hasAud bool
	for _, tr := range mf.Tracks {
		if tr.Kind == "vide" && tr.Codec == "avc1" && len(tr.Samples) > 0 {
			if sets, lengths, err := tr.AnnexB(); err == nil && len(sets) > 0 && lengths > 0 {
				hasVid = true
			}
		}
		if tr.Kind == "soun" && tr.Codec == "mp4a" && len(tr.Samples) > 0 {
			if _, err := aac.NewDecoder(tr.Config); err == nil {
				hasAud = true
			}
		}
	}
	if !hasVid || !hasAud {
		t.Fatalf("SampleMP4URL missing valid H.264/AAC tracks: hasVid=%v hasAud=%v", hasVid, hasAud)
	}
	t.Logf("Verified SampleMP4URL (%d bytes, dur=%v): valid H.264 + AAC", sn, mf.Duration)
}
