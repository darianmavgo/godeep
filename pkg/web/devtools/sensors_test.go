package devtools

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The orientation of the Sensors panel reaches the events and the sensors of a page, also
// of one that is loaded later.
func TestSensorsOrientation(t *testing.T) {
	url := site(t, map[string]string{"/": `<p>hello`, "/b": `<p>other`})
	b := newTab(t, url+"/")
	c := newTalker(t, b)
	c.must("Emulation.setFocusEmulationEnabled", `{"enabled":true}`)
	c.asked(`window.said = []; const three = (e) => [e.alpha, e.beta, e.gamma].map((v) => v === null ? "null" : v.toFixed(1)).join(" ");
		addEventListener("deviceorientation", (e) => said.push(three(e) + " " + e.absolute))`)
	b.show()
	c.evals(`said.join()`, "null null null false") // as in Chromium on a computer without sensors
	c.must("DeviceOrientation.setDeviceOrientationOverride", `{"alpha":20,"beta":30,"gamma":40}`)
	b.show()
	c.evals(`said.at(-1)`, "20.0 30.0 40.0 false")
	c.asked(`window.s = new RelativeOrientationSensor; s.onreading = () => said.push(s.quaternion.map((v) => v.toFixed(6)).join()); s.start()`)
	b.show()
	b.show()
	c.evals(`said.at(-1)`, "0.182531,0.367707,0.244718,0.878400") // Chromium 162's
	c.must("DeviceOrientation.setDeviceOrientationOverride", `{"alpha":90,"beta":0,"gamma":0}`)
	time.Sleep(120 * time.Millisecond) // it is read ten times a second
	b.show()
	c.evals(`said.slice(-2).sort().join("|")`, "0.000000,0.000000,0.707107,0.707107|90.0 0.0 0.0 false")

	c.ask("Page.navigate", `{"url":"`+url+`/b"}`)
	c.asked(`window.said = []; addEventListener("deviceorientation", (e) => said.push(e.alpha), { once: true })`)
	b.show()
	c.evals(`said.join()`, "90")
	c.must("DeviceOrientation.clearDeviceOrientationOverride", `{}`)

	for _, bad := range []string{`{}`, `{"alpha":360,"beta":0,"gamma":0}`, `{"alpha":0,"beta":180,"gamma":0}`, `{"alpha":0,"beta":0,"gamma":-91}`, `{"alpha":"x","beta":0,"gamma":0}`} {
		if got := c.ask("DeviceOrientation.setDeviceOrientationOverride", bad); !strings.HasPrefix(got, "error: Invalid par") && !strings.HasPrefix(got, "error: Failed to convert") {
			t.Errorf("%s: %s", bad, got)
		}
	}
}

// Other sensors, how often they are read, and those that go or aren't there.
func TestSensorsMadeUp(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<p>hello`})+"/")
	c := newTalker(t, b)
	c.must("Emulation.setFocusEmulationEnabled", `{"enabled":true}`)
	c.asked(`window.said = []; window.make = (C, o) => { const s = new C(o); s.onerror = (e) => said.push(e.error.name + ": " + e.error.message);
		s.onactivate = () => said.push("active"); s.onreading = () => said.push([s.x, s.y, s.z].join()); s.start(); return s; }; make(Gyroscope)`)
	b.show()
	b.show()
	c.evals(`said.join()`, "NotReadableError: Could not connect to a sensor")
	c.must("Emulation.setSensorOverrideEnabled", `{"enabled":true,"type":"gravity","metadata":{"minimumFrequency":0.5,"maximumFrequency":4}}`)
	c.asked(`said = []; window.s = make(GravitySensor, { frequency: 9 })`)
	b.show()
	b.show()
	c.must("Emulation.setSensorOverrideReadings", `{"type":"gravity","reading":{"xyz":{"x":1,"y":-2.26,"z":9.8}}}`)
	time.Sleep(260 * time.Millisecond) // four times a second
	b.show()
	c.evals(`said.join(" ").replace("-2.3000000000000003", "-2.3").replace("9.8000000000000007", "9.8")`, "active 1,-2.3,9.8")
	if got := c.ask("Emulation.getOverriddenSensorInformation", `{"type":"gravity"}`); !strings.Contains(got, `"requestedSamplingFrequency":4`) {
		t.Error(got)
	}
	c.must("Emulation.setSensorOverrideEnabled", `{"enabled":false,"type":"gravity"}`)
	b.show()
	c.evals(`said.at(-1) + s.activated`, "NotReadableError: Could not connect to a sensorfalse")
}

func TestSensorsPosture(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<style>p { color: red } @media (device-posture: folded) { p { color: blue } }</style><p>hello`})+"/")
	c := newTalker(t, b)
	c.asked(`window.said = []; navigator.devicePosture.onchange = () => said.push(navigator.devicePosture.type); matchMedia("(device-posture: folded)").onchange = (e) => said.push(e.matches)`)
	c.evals(`navigator.devicePosture.type`, "continuous")
	c.must("Emulation.setDevicePostureOverride", `{"posture":{"type":"folded"}}`)
	b.show()
	c.evals(`said.map(String).sort().join() + getComputedStyle(document.querySelector("p")).color`, "folded,truergb(0, 0, 255)")
	c.must("Emulation.clearDevicePostureOverride", `{}`)
	b.show()
	c.evals(`navigator.devicePosture.type`, "continuous")
	c.evals(`navigator.connection.saveData`, "false")
	c.must("Emulation.setDataSaverOverride", `{"dataSaverEnabled":true}`)
	c.evals(`navigator.connection.saveData`, "true")
	c.must("Emulation.setDataSaverOverride", `{}`)
	c.evals(`navigator.connection.saveData`, "false")
}

// A device with a hinge has two views, for scripts and for styles.
func TestEmulatedFold(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<script></script><p>hello`})+"/")
	c := newTalker(t, b)
	const views = `JSON.stringify([viewport.segments.map((r) => [r.x, r.y, r.width, r.height].join(" ")), matchMedia("(horizontal-viewport-segments: 2)").matches, matchMedia("(vertical-viewport-segments: 2)").matches])`
	size := `{"width":800,"height":600,"deviceScaleFactor":1,"mobile":false,"displayFeature":{"orientation":"%","offset":290,"maskLength":20}}`
	c.must("Emulation.setDeviceMetricsOverride", strings.Replace(size, "%", "vertical", 1))
	c.evals(views, `[["0 0 290 600","310 0 490 600"],true,false]`)
	c.must("Emulation.setDeviceMetricsOverride", strings.Replace(size, "%", "horizontal", 1))
	c.evals(views, `[["0 0 800 290","0 310 800 290"],false,true]`)
	c.must("Emulation.setDeviceMetricsOverride", `{"width":800,"height":600,"deviceScaleFactor":1,"mobile":false}`)
	c.evals(views, `[["0 0 800 600"],false,false]`)
	for _, bad := range []string{`{"features":[]}`, `{"features":[{"orientation":"vertical","offset":-1,"maskLength":2}]}`, `{"features":[{"orientation":"vertical","offset":799,"maskLength":2}]}`, `{"features":[{"orientation":"up","offset":1,"maskLength":2}]}`} {
		if got := c.ask("Emulation.setDisplayFeaturesOverride", bad); !strings.HasPrefix(got, "error: ") {
			t.Errorf("%s: %s", bad, got)
		}
	}
	c.must("Emulation.setDisplayFeaturesOverride", `{"features":[{"orientation":"vertical","offset":300,"maskLength":0}]}`)
	c.evals(views, `[["0 0 300 600","300 0 500 600"],true,false]`)
	c.must("Emulation.clearDisplayFeaturesOverride", `{}`)
	c.evals(views, `[["0 0 800 600"],false,false]`)
}

func TestTurned(t *testing.T) {
	sum := 0.0
	for _, v := range turned(123, -45, 67) {
		sum += v * v
	}
	if math.Abs(sum-1) > 1e-12 {
		t.Error(sum)
	}
}

// A worker that runs already is in the place that the tools say too.
func TestEmulatedWorkerPlace(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<script>
		window.said = [];
		const w = new Worker(URL.createObjectURL(new Blob(["onmessage = () => postMessage([new Date(0).getHours(), (1234.5).toLocaleString(), navigator.hardwareConcurrency].join())"])));
		w.onmessage = (e) => said.push(e.data);
		w.postMessage(1);
	</script>`})+"/")
	c := newTalker(t, b)
	wait := func(n int) {
		t.Helper()
		for d := 10 * time.Millisecond; d < 3*time.Second && c.eval(`said.length`) != strconv.Itoa(n); d *= 2 {
			time.Sleep(d)
			b.show()
		}
	}
	wait(1)
	c.must("Emulation.setTimezoneOverride", `{"timezoneId":"Asia/Tokyo"}`)
	c.must("Emulation.setLocaleOverride", `{"locale":"de-DE"}`)
	c.must("Emulation.setHardwareConcurrencyOverride", `{"hardwareConcurrency":3}`)
	c.asked(`w.postMessage(1)`)
	wait(2)
	c.evals(`said[1]`, "9,1.234,5,3")
}
