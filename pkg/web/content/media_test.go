package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/paint"
	"godeep/pkg/web/fetch"
)

func TestGM7GetUserMediaAndVideoSelfViewRender(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><html><body style="margin:0;background:#000">
			<video id="self" width="320" height="180" autoplay muted></video>
			<div id="info">pending</div>
			<script>
				navigator.mediaDevices.getUserMedia({ video: { width: 320, height: 180 }, audio: true }).then((stream) => {
					const v = document.getElementById("self");
					v.srcObject = stream;
					const vt = stream.getVideoTracks()[0];
					const at = stream.getAudioTracks()[0];
					const s = vt.getSettings();
					document.getElementById("info").textContent = vt.kind + ":" + s.width + "x" + s.height + "|" + at.kind + ":" + at.getSettings().sampleRate;
				});
			</script>
		</body></html>`))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := LoadWithOptions(ctx, srv.URL+"/", Options{
		Fetcher:   fetch.New(),
		WallClock: true,
	})
	if err != nil {
		t.Fatalf("LoadWithOptions: %v", err)
	}
	defer p.Close()

	got := p.Doc.ByID("info").TextContent()
	want := "video:320x180|audio:48000"
	if got != want {
		t.Fatalf("info = %q, want %q (jsErrs=%v)", got, want, p.JSErrors)
	}
	videoNode := p.Doc.ByID("self")
	if p.Replaced[videoNode] == nil {
		t.Fatalf("expected live video frame attached to <video#self>")
	}
	root := p.Layout(400)
	img := paint.Paint(root, 400)
	// Top-left SMPTE color bar inside <video> at (10,10) must be non-black.
	c := img.NRGBAAt(10, 10)
	if c.R < 150 {
		t.Fatalf("expected painted self-view video pixel at (10,10), got %+v", c)
	}
}
