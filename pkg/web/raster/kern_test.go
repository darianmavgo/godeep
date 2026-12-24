package skia

import "testing"

// BenchmarkNewPairs measures text whose pairs of letters are all new to the face.
func BenchmarkNewPairs(b *testing.B) {
	const abc = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	fs := NewFonts()
	size := 10.0
	for b.Loop() {
		size += 0.01
		f := fs.Face("sans-serif", size, 400, false)
		for i := range abc {
			for j := range abc {
				f.PairKern(rune(abc[i]), rune(abc[j]))
			}
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(len(abc)*len(abc)), "ns/pair")
}
