package sh

import (
	"slices"
	"testing"
	"time"
)

func TestTonesBegin(t *testing.T) {
	const rate = 48000
	s := make([]float32, 2*rate)
	for _, from := range []int{rate / 2, rate * 3 / 2} {
		next := sine(1000, 100*time.Millisecond, 0.3, 0)
		for i := range rate / 10 {
			v, _, _ := next()
			s[from+i] = float32(v)
		}
	}
	got := tonesBegin(s, 1000, rate)
	if want := []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	if got := tonesBegin(make([]float32, rate), 1000, rate); got != nil {
		t.Errorf("in silence: %v", got)
	}
}
