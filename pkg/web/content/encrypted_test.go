package content

import (
	_ "embed"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// A second or more of Chromium's media/test/data, encrypted with the key that its
// tests use.
var (
	//go:embed testdata/bear-av1-cenc.webm
	sealedWebM []byte
	//go:embed testdata/bear-av1-cenc.mp4
	sealedMP4 []byte
	//go:embed testdata/bear-opus-cenc.mp4
	sealedOpus []byte
)

const clearKeyKit = `<!doctype html><body><script>
	out = [];
	const L = (...a) => out.push(a.join(" ")), B = (s) => new TextEncoder().encode(s), wait = (o, e) => new Promise((r) => o.addEventListener(e, r, { once: true }));
	const jwk = B('{"keys":[{"kty":"oct","kid":"MDEyMzQ1Njc4OTAxMjM0NQ","k":"67wAEWgU0nto7xIq_OSuPA"}]}'.replace("67wAEWgU0nto7xIq_OSuPA", btoa(String.fromCharCode(0xeb, 0xdd, 0x62, 0xf1, 0x68, 0x14, 0xd2, 0x7b, 0x68, 0xef, 0x12, 0x2a, 0xfc, 0xe4, 0xae, 0x3c)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "")));
	const ask = (o) => navigator.requestMediaKeySystemAccess("org.w3.clearkey", [{ initDataTypes: ["webm", "cenc", "keyids"], videoCapabilities: [{ contentType: 'video/webm; codecs="vp8"' }], ...o }]);
	const err = async (name, f) => { try { L(name, await f()); } catch (e) { L(name, e.name + ": " + e.message); } };
	const make = (type, file) => new Promise((ok) => {
		const v = document.createElement("video"), ms = new MediaSource();
		v.muted = true;
		document.body.append(v);
		v.src = URL.createObjectURL(ms);
		ms.onsourceopen = () => { const b = ms.addSourceBuffer(type); b.onupdateend = () => { if (ms.readyState === "open") ms.endOfStream(); }; b.appendBuffer(file); ok(v); };
	});
	const file = (s) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0));
`

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func runClearKey(t *testing.T, script string) string {
	t.Helper()
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", clearKeyKit+script+`</script>`, Options{WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := ""
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end) && !strings.HasSuffix(got, "done"); time.Sleep(5 * time.Millisecond) {
		p.Tick()
		if got, err = p.EvalV8(t.Context(), `out.join("\n")`); err != nil {
			t.Fatal(err)
		}
	}
	return got
}

// Encrypted video and sound wait for their key, and play once a page gives it.
func TestClearKeyPlays(t *testing.T) {
	const script = `
	(async () => {
		for (const [name, type, data] of [["webm", 'video/webm; codecs="av01.0.04M.08"', "WEBM"], ["mp4", 'video/mp4; codecs="av01.0.04M.08"', "MP4"], ["opus", 'audio/mp4; codecs="opus"', "OPUS"]]) {
			const keys = await (await ask()).createMediaKeys(), v = await make(type, file(data));
			let waits = 0;
			v.addEventListener("waitingforkey", () => waits++);
			const e = await wait(v, "encrypted");
			L(name, e.initDataType, e.initData.byteLength, v.readyState);
			await wait(v, "waitingforkey");
			await v.setMediaKeys(keys);
			const s = keys.createSession();
			const said = wait(s, "message");
			await s.generateRequest(e.initDataType, e.initData);
			const m = await said;
			L(m.messageType, new TextDecoder().decode(m.message));
			while (waits < 2) await wait(v, "waitingforkey");
			L("locked", v.readyState);
			await s.update(jwk);
			await wait(v, "canplay");
			await v.play();
			await wait(v, "timeupdate");
			while (v.currentTime < 0.2) await wait(v, "timeupdate");
			L("plays", v.readyState, v.videoWidth, v.videoHeight, v.error);
			v.remove();
			v.removeAttribute("src");
			v.load();
		}
		L("done");
	})().catch((e) => { L(e.stack); L("done"); });`
	got := runClearKey(t, strings.NewReplacer(`"WEBM"`, `"`+b64(sealedWebM)+`"`, `"MP4"`, `"`+b64(sealedMP4)+`"`, `"OPUS"`, `"`+b64(sealedOpus)+`"`).Replace(script))
	const request = `license-request {"kids":["MDEyMzQ1Njc4OTAxMjM0NQ"],"type":"temporary"}`
	want := "webm webm 16 1\n" + request + "\nlocked 1\nplays 4 320 240 \nmp4 cenc 102 1\n" + request + "\nlocked 1\nplays 4 320 240 \nopus cenc 102 1\n" + request + "\nlocked 1\nplays 4 0 0 \ndone"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// Sessions, the statuses of their keys and what is wrong with a request or an
// answer, as Chromium 162 has them.
func TestClearKeySessions(t *testing.T) {
	const script = `
	(async () => {
		await err("widevine", () => navigator.requestMediaKeySystemAccess("com.widevine.alpha", [{}]));
		await err("nothing asked", () => ask({ videoCapabilities: [] }));
		await err("persistent", () => ask({ sessionTypes: ["persistent-license"] }));
		await err("robust", () => ask({ videoCapabilities: [{ contentType: 'video/webm; codecs="vp8"', robustness: "x" }] }));
		const a = await ask({ label: "l", videoCapabilities: [{ contentType: "video/webm" }, { contentType: 'video/webm; codecs="vp9"', encryptionScheme: "cbcs" }] });
		L(a.keySystem, JSON.stringify(a.getConfiguration()));
		const mk = await a.createMediaKeys(), gen = (type, s) => err(type, () => mk.createSession().generateRequest(type, B(s)));
		await gen("webm", ""); await gen("x", "a"); await gen("webm", "a".repeat(513)); await gen("cenc", "a"); await gen("keyids", "x<"); await gen("keyids", '{"kids":["%"]}');
		await gen("cenc", "\0\0\0\x20pssh\0\0\0\0" + "0123456789012345" + "\0\0\0\0");
		const s = mk.createSession(), log = (name) => L(name, s.keyStatuses.size, [...s.keyStatuses].map(([k, v]) => new Uint8Array(k).join() + " " + v).join("; "));
		s.onkeystatuseschange = () => log("changed");
		s.closed.then((why) => L("closed", why));
		await err("too early", () => s.update(jwk));
		await s.generateRequest("keyids", B('/* a comment */{"kids":["AQI"]}'));
		await err("again", () => s.generateRequest("webm", B("a")));
		for (const r of ["", "{}", '{"keys":[{"kty":"oct","kid":"AQI","k":"AQI"}]}']) await err("update", () => s.update(B(r)));
		await s.update(B('{"keys":[{"kty":"oct","kid":"AwI","k":"AAAAAAAAAAAAAAAAAAAAAA"},{"kty":"oct","kid":"AQ","k":"AAAAAAAAAAAAAAAAAAAAAA"}]}'));
		log("updated");
		await new Promise((r) => setTimeout(r, 30));
		await s.remove(); log("removed");
		await new Promise((r) => setTimeout(r, 30));
		await s.close(); log("after");
		await err("late", () => s.update(jwk));
		const v = document.createElement("video"), w = document.createElement("audio");
		const set = v.setMediaKeys(mk);
		L(v.mediaKeys);
		await err("busy", () => v.setMediaKeys(null));
		await set;
		L(v.mediaKeys === mk);
		await err("shared", () => w.setMediaKeys(mk));
		await v.setMediaKeys(null);
		await w.setMediaKeys(mk);
		L(v.mediaKeys, w.mediaKeys === mk);
		L("done");
	})().catch((e) => { L(e.stack); L("done"); });`
	const want = `widevine NotSupportedError: Unsupported keySystem or supportedConfigurations.
nothing asked NotSupportedError: Unsupported keySystem or supportedConfigurations.
persistent NotSupportedError: Unsupported keySystem or supportedConfigurations.
robust NotSupportedError: Unsupported keySystem or supportedConfigurations.
org.w3.clearkey {"audioCapabilities":[],"distinctiveIdentifier":"not-allowed","initDataTypes":["webm","cenc","keyids"],"label":"l","persistentState":"not-allowed","sessionTypes":["temporary"],"videoCapabilities":[{"contentType":"video/webm; codecs=\"vp9\"","encryptionScheme":"cbcs","robustness":""}]}
webm TypeError: GEN The initData parameter is empty.
x NotSupportedError: GEN The initialization data type 'x' is not supported.
webm TypeError: GEN Initialization data for WebM is too long.
cenc TypeError: GEN Initialization data for CENC is incorrect.
keyids TypeError: GEN Not valid JSON: x\u003C
keyids TypeError: GEN 'kids'[0] is not valid base64url encoded. Value: %
cenc NotSupportedError: GEN No supported PSSH box found.
too early InvalidStateError: UPD The session is not callable.
again InvalidStateError: GEN The session is already initialized.
update TypeError: UPD The response parameter is empty.
update TypeError: UPD Invalid response.
update TypeError: UPD Invalid key length.
updated 2 1 usable; 3,2 usable
changed 2 1 usable; 3,2 usable
removed 2 1 released; 3,2 released
changed 2 1 released; 3,2 released
closed closed-by-application
after 0 
late InvalidStateError: UPD The session is already closed.

busy InvalidStateError: Failed to execute 'setMediaKeys' on 'HTMLMediaElement': Another request is in progress.
true
shared QuotaExceededError: The MediaKeys object is already in use by another media element.
 true
done`
	got := strings.NewReplacer("Failed to execute 'generateRequest' on 'MediaKeySession':", "GEN", "Failed to execute 'update' on 'MediaKeySession':", "UPD").Replace(runClearKey(t, script))
	got = strings.Replace(got, "\nchanged 0 ", "", 1) // sooner or later than what follows it
	if got != want {
		t.Errorf("got\n%s", got)
	}
}

// A stream that says of a sample more than it has ends in an error.
func TestClearKeyDamaged(t *testing.T) {
	bad := append([]byte(nil), sealedMP4...)
	i := strings.Index(string(bad), "senc")
	if i < 0 {
		t.Fatal("no senc")
	}
	bad[i+22] = 0x7f // of how much of the first sample isn't encrypted
	got := runClearKey(t, strings.Replace(`
	(async () => {
		const v = await make('video/mp4; codecs="av01.0.04M.08"', file("MP4"));
		await wait(v, "error");
		L(v.error.message);
		L("done");
	})();`, `"MP4"`, `"`+base64.StdEncoding.EncodeToString(bad)+`"`, 1))
	if got != "PipelineStatus::CHUNK_DEMUXER_ERROR_APPEND_FAILED: Incorrect CENC subsample size.\ndone" {
		t.Error(got)
	}
}
