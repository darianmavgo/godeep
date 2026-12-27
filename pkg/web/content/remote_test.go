package content

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// What media elements say of other devices to play on, and of what was decoded, as
// Chromium 162 does on a computer without such devices.
func TestMediaMembers(t *testing.T) {
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	defer srv.Close()
	p, err := LoadHTMLWithOptions(t.Context(), srv.URL+"/", `<!doctype html><video id=v src=vp8.webm></video><audio id=a disableremoteplayback loading=LAZY></audio><script>
		var said = [], no = (e) => said.push(e.name + " " + e.message);
		(async () => {
			await v.remote.prompt().catch(no);
			await v.remote.cancelWatchAvailability(7).catch(no);
			await a.remote.watchAvailability(() => 0).catch(no);
			await v.remote.watchAvailability("x").catch(no);
			await new Promise((ok) => v.remote.watchAvailability((is) => { said.push(is); ok(); }));
			try { new RemotePlayback } catch (e) { no(e) }
			said.push([v.remote.state, v.remote === v.remote, String(v.remote), v.disableRemotePlayback, a.disableRemotePlayback, v.loading, a.loading, v.remote.onconnect, Object.keys(v.controlsList).length, v.controlsList.supports("nodownload")].join());
		})();
	</script>`, Options{Fetcher: withAAC(), ViewportWidth: 800, ViewportHeight: 700, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := ""
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end) && got != "true"; time.Sleep(5 * time.Millisecond) {
		p.Tick()
		p.LayoutBox(800, nil)
		got, _ = p.EvalV8(t.Context(), `said.length === 7 && v.readyState > 1 && v.webkitVideoDecodedByteCount > 0 && v.webkitAudioDecodedByteCount === 0`)
	}
	if got != "true" {
		t.Error("nothing was decoded")
	}
	got, _ = p.EvalV8(t.Context(), `v.currentTime = 0.744 + 0.001; said.join("\n") + "\n" + v.currentTime`)
	if want := `InvalidAccessError Failed to execute 'prompt' on 'RemotePlayback': RemotePlayback::prompt() requires user gesture.
NotFoundError Failed to execute 'cancelWatchAvailability' on 'RemotePlayback': A callback with the given id is not found.
InvalidStateError Failed to execute 'watchAvailability' on 'RemotePlayback': disableRemotePlayback attribute is present.
TypeError Failed to execute 'watchAvailability' on 'RemotePlayback': parameter 1 is not of type 'Function'.
false
TypeError Failed to construct 'RemotePlayback': Illegal constructor
disconnected,true,[object RemotePlayback],false,true,eager,lazy,,0,true
0.745`; got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
