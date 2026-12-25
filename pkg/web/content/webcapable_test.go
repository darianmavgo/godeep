package content

import "testing"

// The answers are Chromium 162's, from the same questions.
func TestMediaCapabilities(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.com/", `<script>
		out = [];
		const v = { width: 800, height: 600, bitrate: 3000, framerate: 24 }, on = navigator.mediaCapabilities;
		const ask = (f, c) => on[f](c).then((r) => out.push(Object.values(r).map((x) => (x === null ? "-" : +x)).join("")), (e) => out.push(e.message.replace(/^.*'MediaCapabilities': /, "")));
		const film = (contentType, more) => ask("decodingInfo", { type: "file", video: { ...v, contentType, ...more } });
		const call = (f, contentType, more) => ask(f, { type: "webrtc", video: { ...v, contentType, ...more } });
		(async () => {
			await film('video/webm; codecs="vp8"');
			await film("video/webm; codecs=vp9");
			await film('video/mp4; codecs="av01.0.05M.08"');
			await film('video/webm; codecs="vp09.02.51.10.01.09.16.09.00"', { hdrMetadataType: "smpteSt2086" });
			await film('video/webm; codecs="vp09.00.10.08"', { hdrMetadataType: "smpteSt2086" });
			await film('video/webm; codecs="vp09.00.10.08"', { colorGamut: "rec2020", transferFunction: "pq" });
			await film("video/webm; codecs=vp8; width=3");
			await film("video/webm; codecs=vp8", { framerate: "24000/1001" });
			await film("video/webm; codecs=vp8", { colorGamut: "x" });
			await ask("decodingInfo", { type: "media-source", audio: { contentType: "audio/ogg; codecs=opus" } });
			await ask("decodingInfo", { type: "file", audio: { contentType: "audio/ogg; codecs=opus" } });
			await ask("decodingInfo", { type: "file" });
			await ask("decodingInfo", null);
			await call("decodingInfo", "video/VP9");
			await call("decodingInfo", "video/VP8", { spatialScalability: true });
			await call("encodingInfo", "video/AV1", { scalabilityMode: "L3T3_KEY" });
			await call("encodingInfo", "video/VP8", { scalabilityMode: "L2T1" });
			await call("encodingInfo", "video/webm; codecs=vp8");
			await ask("encodingInfo", { type: "record", video: { ...v, contentType: "video/webm; codecs=vp8" } });
			out.push(Object.getOwnPropertyNames(on).length + " " + on.decodingInfo.length);
		})();
	</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const want = `011-
000-
011-
111-
000-
000-
The video configuration dictionary is not valid.
Failed to read the 'video' property from 'MediaConfiguration': Failed to read the 'framerate' property from 'VideoConfiguration': The provided double value is non-finite.
Failed to read the 'video' property from 'MediaConfiguration': Failed to read the 'colorGamut' property from 'VideoConfiguration': The provided value 'x' is not a valid enum value of type ColorGamut.
000-
111-
The configuration dictionary has neither |video| nor |audio| specified and needs at least one of them.
The provided value is not of type 'MediaDecodingConfiguration'.
011-
000-
011
000
000
The provided value 'record' is not a valid enum value of type MediaEncodingType.
0 1`
	if got, err := p.EvalV8(t.Context(), `out.join("\n")`); err != nil || got != want {
		t.Errorf("%v\n%s", err, got)
	}
}
