// Package speech turns English text into sound: numbers and letters into
// words (text.go), words into phonemes by spelling rules (rules.go), and
// phonemes into samples with a formant synthesizer (this file), the kind
// early screen readers used. It is small, starts at once and needs no
// recorded voice; it sounds like a machine.
package speech

import (
	"math"
	"strings"
)

// phone is how one phoneme sounds: the resonances of the mouth (Hz), how
// long it lasts at the normal rate, and how much voice and noise go in.
type phone struct {
	f1, f2, f3 float64
	ms         float64
	voice      float64
	noise      float64 // through the formants (aspiration)
	hiss       float64 // through its own filter at hissF
	hissF      float64
	hissW      float64
	stop       bool   // closed, then a burst
	to         string // a diphthong glides to this one
}

var phones = map[string]phone{
	// vowels
	"IY": {f1: 280, f2: 2250, f3: 2950, ms: 130, voice: 1},
	"IH": {f1: 400, f2: 1920, f3: 2560, ms: 95, voice: 1},
	"EH": {f1: 550, f2: 1770, f3: 2490, ms: 110, voice: 1},
	"AE": {f1: 690, f2: 1660, f3: 2430, ms: 145, voice: 1},
	"AA": {f1: 710, f2: 1100, f3: 2540, ms: 145, voice: 1},
	"AO": {f1: 590, f2: 880, f3: 2540, ms: 145, voice: 1},
	"UH": {f1: 450, f2: 1030, f3: 2380, ms: 95, voice: 1},
	"UW": {f1: 310, f2: 950, f3: 2300, ms: 130, voice: 1},
	"AH": {f1: 620, f2: 1200, f3: 2550, ms: 100, voice: 1},
	"AX": {f1: 500, f2: 1400, f3: 2500, ms: 60, voice: 0.8},
	"ER": {f1: 470, f2: 1270, f3: 1600, ms: 135, voice: 1},
	"EY": {f1: 480, f2: 1900, f3: 2550, ms: 155, voice: 1, to: "IY"},
	"AY": {f1: 710, f2: 1150, f3: 2500, ms: 180, voice: 1, to: "IY"},
	"OY": {f1: 560, f2: 880, f3: 2500, ms: 190, voice: 1, to: "IY"},
	"AW": {f1: 710, f2: 1250, f3: 2500, ms: 180, voice: 1, to: "UW"},
	"OW": {f1: 530, f2: 1000, f3: 2400, ms: 155, voice: 1, to: "UW"},
	// glides, liquids, nasals
	"W":  {f1: 300, f2: 650, f3: 2200, ms: 65, voice: 0.7},
	"Y":  {f1: 270, f2: 2200, f3: 3000, ms: 60, voice: 0.7},
	"R":  {f1: 330, f2: 1150, f3: 1450, ms: 70, voice: 0.75},
	"L":  {f1: 350, f2: 1050, f3: 2800, ms: 65, voice: 0.75},
	"M":  {f1: 270, f2: 1000, f3: 2200, ms: 75, voice: 0.5},
	"N":  {f1: 270, f2: 1550, f3: 2600, ms: 70, voice: 0.5},
	"NG": {f1: 270, f2: 2000, f3: 2650, ms: 85, voice: 0.5},
	// fricatives
	"S":  {f1: 320, f2: 1400, f3: 2550, ms: 110, hiss: 0.32, hissF: 6200, hissW: 2000},
	"Z":  {f1: 300, f2: 1400, f3: 2550, ms: 80, voice: 0.35, hiss: 0.18, hissF: 6000, hissW: 2000},
	"SH": {f1: 320, f2: 1800, f3: 2500, ms: 115, hiss: 0.36, hissF: 2900, hissW: 1200},
	"ZH": {f1: 300, f2: 1800, f3: 2500, ms: 80, voice: 0.35, hiss: 0.18, hissF: 2900, hissW: 1200},
	"F":  {f1: 320, f2: 1000, f3: 2300, ms: 95, hiss: 0.13, hissF: 6500, hissW: 6000},
	"V":  {f1: 270, f2: 1000, f3: 2300, ms: 60, voice: 0.45, hiss: 0.05, hissF: 6500, hissW: 6000},
	"TH": {f1: 320, f2: 1350, f3: 2600, ms: 90, hiss: 0.1, hissF: 5500, hissW: 5000},
	"DH": {f1: 280, f2: 1350, f3: 2600, ms: 45, voice: 0.45, hiss: 0.03, hissF: 5500, hissW: 5000},
	"HH": {f1: 500, f2: 1500, f3: 2500, ms: 60, noise: 0.5},
	// stops: ms is the closure
	"P": {f1: 300, f2: 800, f3: 2200, ms: 65, stop: true, hiss: 0.2, hissF: 900, hissW: 900, noise: 0.35},
	"B": {f1: 250, f2: 800, f3: 2200, ms: 55, stop: true, voice: 0.2, hiss: 0.12, hissF: 800, hissW: 800},
	"T": {f1: 320, f2: 1750, f3: 2650, ms: 55, stop: true, hiss: 0.4, hissF: 4300, hissW: 2200, noise: 0.3},
	"D": {f1: 250, f2: 1750, f3: 2650, ms: 45, stop: true, voice: 0.2, hiss: 0.2, hissF: 4000, hissW: 2200},
	"K": {f1: 300, f2: 1900, f3: 2300, ms: 60, stop: true, hiss: 0.4, hissF: 2100, hissW: 900, noise: 0.35},
	"G": {f1: 250, f2: 1900, f3: 2300, ms: 50, stop: true, voice: 0.2, hiss: 0.2, hissF: 2000, hissW: 900},
	// pauses: between words nothing, at a comma, at the end of a sentence
	",": {f1: 500, f2: 1500, f3: 2500, ms: 180},
	".": {f1: 500, f2: 1500, f3: 2500, ms: 330},
}

func vowel(p string) bool {
	return len(p) == 2 && strings.ContainsRune("AEIOU", rune(p[0]))
}

// target is the sound wanted at one moment; the synthesizer moves
// smoothly from one to the next.
type target struct {
	phone
	n     int // samples
	glide int // of these, the first are the move from the one before
	pitch float64
}

// Speak is the sound of text at rate samples a second, wpm words a minute
// (170 is normal): call next until ok is false. Samples are within ±1.
func Speak(text string, rate, wpm int) (next func() (v float64, ok bool)) {
	if wpm <= 0 {
		wpm = 170
	}
	ts := plan(Phonemes(text), float64(rate), 170/float64(min(max(wpm, 80), 400)))
	s := &synth{rate: float64(rate), ts: ts, seed: 1}
	return s.next
}

// plan gives every phoneme its length and pitch.
func plan(ph []string, rate, slow float64) []target {
	var out []target
	samples := func(ms float64) int { return int(ms * slow * rate / 1000) }
	add := func(p phone, ms, glide, pitch float64) {
		n := samples(ms)
		out = append(out, target{phone: p, n: n, glide: min(n, samples(glide)), pitch: pitch})
	}
	// A sentence's pitch falls along it, rises a little on stressed
	// vowels, and at the end of a question.
	start := 0
	for start < len(ph) {
		end := start
		for end < len(ph) && ph[end] != "." && ph[end] != "?" {
			end++
		}
		ask := end < len(ph) && ph[end] == "?"
		n := float64(max(1, end-start))
		for i := start; i < min(end+1, len(ph)); i++ {
			name := ph[i]
			if name == "?" {
				name = "."
			}
			stress := strings.HasSuffix(name, "1")
			name = strings.TrimSuffix(name, "1")
			if name == " " {
				continue
			}
			p, ok := phones[name]
			if !ok {
				continue
			}
			at := float64(i-start) / n
			pitch := 128 - 30*at
			if ask && at > 0.75 {
				pitch = 105 + 160*(at-0.75)
			}
			ms := p.ms
			if vowel(name) {
				if stress {
					pitch += 14
					ms *= 1.15
				}
				if i+1 >= end || i+2 >= end && !vowel(strings.TrimSuffix(ph[i+1], "1")) {
					ms *= 1.35 // the last syllable is longer
				}
			}
			switch {
			case p.stop:
				shut := p
				shut.hiss, shut.noise = 0, 0
				add(shut, ms, 25, pitch)
				burst := p
				burst.voice = 0
				breath := p.noise
				burst.noise = 0
				add(burst, 12, 1, pitch)
				if breath > 0 && i+1 < end && vowel(strings.TrimSuffix(ph[i+1], "1")) {
					// the breath after p, t, k already has the vowel's shape
					v := phones[strings.TrimSuffix(ph[i+1], "1")]
					v.voice, v.noise, v.hiss, v.to = 0, breath, 0, ""
					add(v, 35, 15, pitch)
				}
			case p.to != "":
				q := phones[p.to]
				q.voice = p.voice
				add(p, ms*0.45, 35, pitch)
				q.f1, q.f2, q.f3 = (q.f1*3+p.f1)/4, (q.f2*3+p.f2)/4, (q.f3*3+p.f3)/4
				add(q, ms*0.55, ms*0.5, pitch-4)
			case vowel(name):
				add(p, ms, 45, pitch)
			default:
				add(p, ms, 30, pitch)
			}
		}
		start = end + 1
	}
	return out
}

// resonator is a two-pole filter: one formant.
type resonator struct{ y1, y2 float64 }

func (r *resonator) run(x, f, bw, rate float64) float64 {
	c := -math.Exp(-2 * math.Pi * bw / rate)
	b := 2 * math.Exp(-math.Pi*bw/rate) * math.Cos(2*math.Pi*f/rate)
	y := (1-b-c)*x + b*r.y1 + c*r.y2
	r.y2, r.y1 = r.y1, y
	return y
}

type synth struct {
	rate float64
	ts   []target
	i, k int
	from phone
	fp   float64 // the pitch came from
	seed uint32

	phase    float64
	glot     float64
	res      [5]resonator
	hiss     resonator
	hissPrev float64
	tail     int
}

// breath is white noise.
func (s *synth) white() float64 {
	s.seed ^= s.seed << 13
	s.seed ^= s.seed >> 17
	s.seed ^= s.seed << 5
	return float64(int32(s.seed)) / (1 << 31)
}

func (s *synth) next() (float64, bool) {
	for s.i < len(s.ts) && s.k >= s.ts[s.i].n {
		s.from, s.fp = s.ts[s.i].phone, s.ts[s.i].pitch
		s.i, s.k = s.i+1, 0
	}
	if s.i >= len(s.ts) {
		if s.tail++; s.tail > int(s.rate/20) || len(s.ts) == 0 {
			return 0, false
		}
		return s.sound(phone{f1: 500, f2: 1500, f3: 2500}, 100), true
	}
	t := s.ts[s.i]
	p, pitch := t.phone, t.pitch
	if s.k < t.glide && s.i > 0 {
		a := float64(s.k) / float64(t.glide)
		a = a * a * (3 - 2*a)
		mix := func(x, y float64) float64 { return x + (y-x)*a }
		p.f1, p.f2, p.f3 = mix(s.from.f1, p.f1), mix(s.from.f2, p.f2), mix(s.from.f3, p.f3)
		p.voice, p.noise, p.hiss = mix(s.from.voice, p.voice), mix(s.from.noise, p.noise), mix(s.from.hiss, p.hiss)
		if p.hissF == 0 { // a hiss dying away keeps its color
			p.hissF, p.hissW = s.from.hissF, s.from.hissW
		}
		pitch = mix(s.fp, pitch)
	}
	s.k++
	return s.sound(p, pitch), true
}

func (s *synth) sound(p phone, pitch float64) float64 {
	// The voice: each opening of the vocal folds is a smooth pulse that
	// ends abruptly, and the ear hears its slope.
	s.phase += pitch / s.rate
	if s.phase >= 1 {
		s.phase--
	}
	g := 0.0
	if x := s.phase / 0.6; x < 1 {
		g = x * x * (1 - x) * 6.75
	}
	slope := (g - s.glot) * s.rate / 900
	s.glot = g
	n := s.white()
	x := slope*p.voice + n*p.noise*0.35
	for i, f := range [5]float64{p.f1, p.f2, p.f3, 3500, 4500} {
		x = s.res[i].run(x, f, [5]float64{70, 90, 140, 250, 350}[i], s.rate)
	}
	if p.hissF > 0 {
		// a band of noise: the resonator's gain at low frequencies is 1,
		// so its difference leaves the band alone
		h := s.hiss.run(n, p.hissF, p.hissW, s.rate)
		x += (h - s.hissPrev) * p.hiss * 1.6
		s.hissPrev = h
	}
	return math.Tanh(x * 0.55)
}
