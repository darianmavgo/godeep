package devtools

import "testing"

// TestTracedCrypto has crypto.subtle in a recording, as Chromium's timeline-crypto.js asks.
func TestTracedCrypto(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<title>x</title>"})+"/")
	c := newTalker(t, b)
	c.must("Tracing.start", recordAll)
	c.asked(`(async () => {
		const s = crypto.subtle, key = await s.generateKey({ name: "AES-CBC", length: 256 }, false, ["encrypt", "decrypt"]), iv = new Uint8Array(16);
		globalThis.back = await s.decrypt({ name: "AES-CBC", iv }, key, await s.encrypt({ name: "AES-CBC", iv }, key, new Uint8Array(512)));
		await s.digest("SHA-256", iv);
	})()`)
	b.tick()
	m := c.recording()
	if got := c.eval("String(back.byteLength)"); got != "512" {
		t.Errorf("%s bytes back", got)
	}
	for _, name := range []string{"DoGenerateKey", "DoEncrypt", "DoDecrypt", "DoDigest"} {
		for _, name := range []string{name, name + "Reply"} {
			if l := m[name]; len(l) != 1 || l[0].Ph != "X" || l[0].Cat != "disabled-by-default-devtools.timeline" || len(l[0].Args) != 0 {
				t.Errorf("%s: %+v", name, l)
			}
		}
	}
}
