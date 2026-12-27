package content

import (
	"context"
	"image/color"
	"testing"
	"time"
)

// A script gets the color that the person picked, and learns why there is none.
func TestEyeDropper(t *testing.T) {
	picks := make(chan bool)
	may := Permissions{PickColor: func(ctx context.Context) (color.NRGBA, bool) {
		select {
		case ok := <-picks:
			return color.NRGBA{R: 1, G: 171, B: 255, A: 255}, ok
		case <-ctx.Done():
			return color.NRGBA{}, false
		}
	}}
	p, err := LoadHTMLWithOptions(t.Context(), "https://plant.test/", `<body><button id=b onclick="go()">b</button><script>
	let said = "", stop, second = "";
	const say = (e) => said = e.name + ": " + e.message + second;
	const go = () => {
		stop = new AbortController();
		new EyeDropper().open({ signal: stop.signal }).then((r) => said = JSON.stringify(r) + second, say);
		new EyeDropper().open().catch((e) => second = " " + e.name);
	};
	new EyeDropper().open().catch(say);
	</script>`, Options{ViewportWidth: 400, ViewportHeight: 300, WallClock: true, Permissions: may})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	want := func(what string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); eval(t, p, "said") != what; time.Sleep(5 * time.Millisecond) {
			p.Tick()
			if time.Now().After(end) {
				t.Fatalf("got %q, want %q", eval(t, p, "said"), what)
			}
		}
	}
	want("NotAllowedError: Failed to execute 'open' on 'EyeDropper': EyeDropper::open() requires user gesture.")
	clickID(t, p, "b")
	picks <- true
	want(`{"sRGBHex":"#01abff"} InvalidStateError`)
	clickID(t, p, "b")
	picks <- false
	want("AbortError: The user canceled the selection. InvalidStateError")
	clickID(t, p, "b")
	eval(t, p, `stop.abort(new RangeError("enough")); ""`)
	want("RangeError: enough InvalidStateError")
}
