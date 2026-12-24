package v8

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"hash/adler32"
	"hash/crc32"
	"io"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// The optimizing compiler has to compute what the plain engine does. These
// scripts are heavy on numbers: packing and hashes, whose results Go's own
// libraries know too, and random programs.

//go:embed testdata/numbers.js
var numbersJS string

// tiersToCompare are the plain engine and then those that optimize at
// different times, so that code is optimized with little and much feedback.
func tiersToCompare() map[string]TierConfig {
	const never = 1 << 30
	m := map[string]TierConfig{"pages": DefaultTierConfig()}
	add := func(name string, maglev, turboshaft, native int) {
		c := DefaultTierConfig()
		c.MaglevThreshold, c.TurboshaftThreshold, c.NativeThreshold = maglev, turboshaft, native
		if maglev < 8 || turboshaft < 8 {
			c.SparkplugThreshold, c.OSRLoopThreshold = 1, 4
		}
		m[name] = c
	}
	add("plain", never, never, 0)
	add("maglev", 4, never, 0)
	add("turboshaft early", 2, 3, 0)
	add("turboshaft", 32, 128, 0)
	add("turboshaft alone", never, 40, 0)
	add("machine code", 2, 3, 1)
	return m
}

func evalIn(t *testing.T, cfg TierConfig, src string) string {
	t.Helper()
	iso := NewIsolate(cfg)
	// A wrong number can make a loop endless.
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	v, err := iso.Eval(ctx, src)
	if err != nil {
		return "error: " + err.Error()
	}
	return v.ToString()
}

// packed returns texts of different kinds: numbers, few letters, noise.
func packed(r *rand.Rand, kind, n int) []byte {
	var b bytes.Buffer
	for i := 0; b.Len() < n; i++ {
		switch kind {
		case 0:
			fmt.Fprintf(&b, "%d,", i)
		case 1:
			b.WriteByte("abcd"[r.Intn(4)])
		case 2:
			b.WriteByte(byte(r.Intn(256)))
		default:
			fmt.Fprintf(&b, `{"id":%d,"name":"%x"},`, r.Intn(1000), r.Intn(1<<20))
		}
	}
	return b.Bytes()[:n]
}

func TestNumbersAsGo(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for name, cfg := range tiersToCompare() {
		for kind := range 4 {
			data := packed(r, kind, 3000+r.Intn(9000))
			level := []int{1, 6, 9}[r.Intn(3)]
			var z bytes.Buffer
			w, err := flate.NewWriter(&z, level)
			if err != nil {
				t.Fatal(err)
			}
			w.Write(data)
			w.Close()
			b64 := base64.StdEncoding.EncodeToString
			got := evalIn(t, cfg, numbersJS+fmt.Sprintf(`
const data = Uint8Array.fromBase64(%q), z = Uint8Array.fromBase64(%q), out = [];
for (let k = 0; k < 3; k++) {
	let u; try { u = inflate(z) } catch (e) { u = String(e) }
	out.push([typeof u == "string" ? u : sha256(u), crc32(data), adler32(data), md5(data), sha1(data), sha256(data)].join(" "));
}
out.join("\n") + "\n" + deflate(data).toBase64()`, b64(data), b64(z.Bytes())))
			s256, s1, m5 := sha256.Sum256(data), sha1.Sum(data), md5.Sum(data)
			h := hex.EncodeToString
			line := fmt.Sprintf("%s %d %d %s %s %s\n", h(s256[:]), crc32.ChecksumIEEE(data), adler32.Checksum(data), h(m5[:]), h(s1[:]), h(s256[:]))
			rest, ok := strings.CutPrefix(got, strings.Repeat(line, 3))
			if !ok {
				t.Errorf("%s, data %d, level %d:\n got %.600s\nwant %s three times", name, kind, level, got, line)
				continue
			}
			p, err := base64.StdEncoding.DecodeString(rest)
			if err != nil {
				t.Fatal(err)
			}
			if back, err := io.ReadAll(flate.NewReader(bytes.NewReader(p))); err != nil || !bytes.Equal(back, data) {
				t.Errorf("%s, data %d: what deflate made doesn't unpack to the same: %v", name, kind, err)
			}
		}
	}
}

// numberProgram makes a random program: a state machine with labelled loops,
// a switch, typed arrays and 32-bit arithmetic, and a catch block now and then.
type numberProgram struct {
	r     *rand.Rand
	b     strings.Builder
	depth int
	loops int
}

func (g *numberProgram) expr(d int) string {
	r := g.r
	if d == 0 || r.Intn(5) == 0 {
		switch r.Intn(9) {
		case 0:
			return fmt.Sprint([]int{0, 1, 2, 3, 7, 15, 31, 32, 255, 65535, 1 << 30, 1<<31 - 1, 1 << 31, 1<<32 - 1, -1, -2147483648}[r.Intn(16)])
		case 1:
			return "K" // constant of the function: what hoisting moves
		case 2:
			return fmt.Sprintf("st.%c", "pq"[r.Intn(2)])
		default:
			return fmt.Sprintf("%c", "abcde"[r.Intn(5)])
		}
	}
	x := func() string { return g.expr(d - 1) }
	switch r.Intn(16) {
	case 0, 1:
		return "(" + x() + "+" + x() + "|0)"
	case 2:
		return "(" + x() + " - " + x() + ")"
	case 3:
		return "Math.imul(" + x() + "," + x() + ")"
	case 4:
		return "(" + x() + "<<" + x() + ")"
	case 5:
		return "(" + x() + ">>" + x() + ")"
	case 6:
		return "(" + x() + ">>>" + x() + ")"
	case 7:
		return "(" + x() + "&" + x() + ")"
	case 8:
		return "(" + x() + "|" + x() + ")"
	case 9:
		return "(" + x() + "^" + x() + ")"
	case 10:
		return "(~" + x() + ")"
	case 11:
		return "(" + x() + "%" + fmt.Sprint(2+r.Intn(70000)) + ")"
	case 12:
		return "(" + x() + "<" + x() + "?" + x() + ":" + x() + ")"
	default:
		return []string{"U8", "I16", "I32", "U32", "F64"}[r.Intn(5)] + "[" + x() + "&63]"
	}
}

func (g *numberProgram) line(s string, a ...any) {
	fmt.Fprintf(&g.b, strings.Repeat("\t", g.depth+1)+s+"\n", a...)
}

func (g *numberProgram) block(n int, in []string) {
	g.depth++
	defer func() { g.depth-- }()
	for range n {
		r := g.r
		kind := r.Intn(16)
		if g.depth > 4 && kind > 9 {
			kind = r.Intn(9)
		}
		switch kind {
		case 0, 1, 2, 3:
			g.line("%c = %s;", "abcde"[r.Intn(5)], g.expr(3))
		case 4:
			g.line("%c %s %s;", "abcde"[r.Intn(5)], []string{"+=", "-=", "^=", "|=", "<<=", ">>>="}[r.Intn(6)], g.expr(2))
		case 5, 6:
			g.line("%s[%s&63] = %s;", []string{"U8", "I16", "I32", "U32", "F64"}[r.Intn(5)], g.expr(1), g.expr(3))
		case 7:
			g.line("st.%c = %s;", "pq"[r.Intn(2)], g.expr(2))
		case 8, 9:
			if len(in) > 0 {
				g.line("if (%s) %s %s;", g.expr(2), []string{"break", "continue"}[r.Intn(2)], in[r.Intn(len(in))])
			}
		case 10, 11:
			g.line("if (%s) {", g.expr(2))
			g.block(1+r.Intn(3), in)
			g.line("} else {")
			g.block(1+r.Intn(2), in)
			g.line("}")
		case 12, 13, 14:
			g.loops++
			l := fmt.Sprintf("L%d", g.loops)
			head := fmt.Sprintf("for (let i%d = 0; i%[1]d < %d; i%[1]d++)", g.loops, 2+r.Intn(9))
			if r.Intn(2) == 0 {
				head = "for (;;)"
			}
			g.line("%s: %s {", l, head)
			g.line("\tif (--fuel < 0) break %s;", l)
			g.block(1+r.Intn(4), append(in[:len(in):len(in)], l))
			g.line("}")
		default:
			if r.Intn(3) == 0 {
				g.line("try { if (%s) throw %s; %c = K;", g.expr(1), g.expr(1), "abcde"[r.Intn(5)])
				g.block(1, in)
				g.line("} catch (x) { %c = x; }", "abcde"[r.Intn(5)])
				continue
			}
			g.line("switch (%s & 3) {", g.expr(1))
			for c := range 3 {
				g.line("case %d:", c)
				g.block(1, in)
				if r.Intn(2) == 0 {
					g.line("\tbreak;")
				}
			}
			g.line("}")
		}
	}
}

func randomProgram(seed int64) string {
	g := &numberProgram{r: rand.New(rand.NewSource(seed))}
	fmt.Fprintf(&g.b, `const B = new ArrayBuffer(512), U8 = new Uint8Array(B), I16 = new Int16Array(B), I32 = new Int32Array(B), U32 = new Uint32Array(B), F64 = new Float64Array(64);
function f(st, a, b, c, d, e) {
	const K = st.k; let fuel = 200;
`)
	g.block(3+g.r.Intn(4), nil)
	g.b.WriteString(`	return [a, b, c, d, e, st.p, st.q].join();
}
let s = 1, h = 0; const rnd = () => (s = Math.imul(s, 48271) + 11 | 0);
const out = [];
for (let n = 0; n < 60; n++) {
	out.push(f({k: n > 50 ? rnd() / 3 : rnd() >> 8, p: rnd(), q: n}, rnd(), rnd() & 255, n, rnd() >>> 0, rnd() >> 20));
}
out.push(U8.join(), F64.join());
out.join("\n")`)
	return g.b.String()
}

func TestNumbersInEveryTier(t *testing.T) {
	n := int64(400)
	if testing.Short() {
		n = 60
	}
	tiers := tiersToCompare()
	plain := tiers["plain"]
	delete(tiers, "plain")
	for seed := range n {
		src := randomProgram(seed)
		want := evalIn(t, plain, src)
		if strings.HasPrefix(want, "error") {
			t.Fatalf("seed %d: %s\n%s", seed, want, src)
		}
		for name, cfg := range tiers {
			got := evalIn(t, cfg, src)
			if got == want {
				continue
			}
			g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
			i := 0
			for i < len(g)-1 && i < len(w)-1 && g[i] == w[i] {
				i++
			}
			t.Errorf("seed %d, %s, call %d:\n got %.300s\nwant %.300s", seed, name, i, g[i], w[i])
		}
	}
}
