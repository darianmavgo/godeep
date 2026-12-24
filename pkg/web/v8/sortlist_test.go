package v8

import "testing"

// The numbers are how many times Chromium asks the comparison function, and a
// sum over which elements it asks about, in order.
func TestSortAsksAsV8(t *testing.T) {
	const asks = `function asks(l) { let n = 0, h = 7; const s = [...l].map((v, i) => [v, i]); s.sort((a, b) => { n++; h = (h * 31 + a[1] * 7 + b[1]) % 1000003; return a[0] - b[0]; });
for (let i = 1; i < s.length; i++) if (s[i - 1][0] > s[i][0] || s[i - 1][0] === s[i][0] && s[i - 1][1] > s[i][1]) return "wrong at " + i; return n + ":" + h; }
function mix(n, m) { let x = 12345; return Array.from({ length: n }, () => (x = (x * 1103515245 + 12345) % 2147483648) % m); }
const up = (n) => Array.from({ length: n }, (_, i) => i);
[asks(mix(8, 100)), asks(mix(9, 100)), asks(up(500)), asks(up(500).reverse()), asks(mix(63, 10)), asks(mix(64, 1000)), asks(mix(1000, 1e6)), asks(mix(5000, 20)), asks([...up(300), ...up(200), 5, 6, 7]),
asks(up(2000).map((i) => i % 97 ? i : 0)), asks([...up(400).map((i) => i + 500), ...up(500)]), asks(up(3000).map((i) => i >> 4 ^ 3))].join(" ")`
	got, err := NewIsolate(DefaultTierConfig()).Eval(t.Context(), asks)
	if err != nil {
		t.Fatal(err)
	}
	if want := "13:886165 16:720007 499:514070 499:514070 286:765718 302:986104 8633:380430 29477:54398 954:285236 2558:797094 925:499083 13677:950358"; got.Str() != want {
		t.Errorf("got  %s\nwant %s", got.Str(), want)
	}
}
