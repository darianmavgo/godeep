package macaudio

import (
	"math"
	"time"
)

// Ode to Joy is the no-argument song: a public-domain theme, equal
// temperament, A4 = 440. The second phrase ends D C C instead of E D D.
func OdeToJoy() func() (left, right float64, ok bool) {
	notes := odePitches()
	quarter := odeQuarter()
	noteFade := SampleRate * 4 / 1000
	songFade := SampleRate * 8 / 1000
	total := len(notes) * quarter
	var i, note, at int
	var phase float64
	return func() (float64, float64, bool) {
		if i >= total {
			return 0, 0, false
		}
		if at >= quarter {
			note++
			at = 0
		}
		phase += 2 * math.Pi * notes[note] / SampleRate
		if phase > 2*math.Pi {
			phase -= 2 * math.Pi
		}
		amp := noteEnv(at, quarter, noteFade) * noteEnv(i, total, songFade)
		s := math.Sin(phase) * amp
		i++
		at++
		return s, s, true
	}
}

// OdeFrames is how many stereo frames OdeToJoy produces.
func OdeFrames() int { return len(odePitches()) * odeQuarter() }

// OdeDuration is the length of OdeToJoy, before the card's silence padding.
func OdeDuration() time.Duration {
	return time.Duration(OdeFrames()) * time.Second / SampleRate
}

func odeQuarter() int { return int(0.29 * SampleRate) }

func odePitches() []float64 {
	c := hz(-9)
	d := hz(-7)
	e := hz(-5)
	f := hz(-4)
	g := hz(-2)
	head := []float64{e, e, f, g, g, f, e, d, c, c, d, e}
	a := append(append([]float64{}, head...), e, d, d)
	b := append(append([]float64{}, head...), d, c, c)
	return append(a, b...)
}

func hz(semi int) float64 { return 440 * math.Pow(2, float64(semi)/12) }

func noteEnv(i, n, fade int) float64 {
	if fade <= 0 || n <= 0 {
		return 1
	}
	if i < fade {
		return float64(i) / float64(fade)
	}
	if n-i < fade {
		return float64(n-i) / float64(fade)
	}
	return 1
}
