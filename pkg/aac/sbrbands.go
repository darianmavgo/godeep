package aac

import (
	"errors"
	"math"
	"slices"
)

// Which bands spectral band replication works on (ISO/IEC 14496-3 4.6.18.3).

var errBands = errors.New("aac: the bands of the high half are damaged")

// sbrHeader is sbr_header (4.4.2.8).
type sbrHeader struct {
	fine                bool // bs_amp_res 0: steps of 1.5 dB
	start, stop, cross  int
	scale, alter, noise int
	limiter, gain       int
	interpolate, smooth bool
}

// sameBands is whether two have the same tables.
func (h sbrHeader) sameBands(o sbrHeader) bool {
	return h.start == o.start && h.stop == o.stop && h.cross == o.cross && h.scale == o.scale && h.alter == o.alter && h.noise == o.noise
}

// patch is bands that are copied up: count from from.
type patch struct{ from, count int }

// sbrBands are the borders of bands, as numbers of QMF bands.
type sbrBands struct {
	first, count int      // of the QMF bands that are made (kx and M)
	res          [2][]int // for envelopes: coarse and fine
	noise        []int
	patches      []patch
}

func nint(x float64) int { return int(math.Floor(x + 0.5)) }

// steps divides from..to in n steps that grow evenly, the smallest first.
func steps(from, to float64, n int) []int {
	d := make([]int, n)
	last := nint(from)
	for i := range d {
		next := nint(from * math.Pow(to/from, float64(i+1)/float64(n)))
		d[i], last = next-last, next
	}
	slices.Sort(d)
	return d
}

var startOffsets = [6][16]int{
	{-8, -7, -6, -5, -4, -3, -2, -1, 0, 1, 2, 3, 4, 5, 6, 7},
	{-5, -4, -3, -2, -1, 0, 1, 2, 3, 4, 5, 6, 7, 9, 11, 13},
	{-5, -3, -2, -1, 0, 1, 2, 3, 4, 5, 6, 7, 9, 11, 13, 16},
	{-6, -4, -2, -1, 0, 1, 2, 3, 4, 5, 6, 7, 9, 11, 13, 16},
	{-4, -2, -1, 0, 1, 2, 3, 4, 5, 6, 7, 9, 11, 13, 16, 20},
	{-2, -1, 0, 1, 2, 3, 4, 5, 6, 7, 9, 11, 13, 16, 20, 24},
}

// master gives the finest borders (4.6.18.3.2). rate is that of the output.
func (h sbrHeader) master(rate int) ([]int, error) {
	low, high, offsets := 3000, 6000, 0
	switch {
	case rate >= 64000:
		low, high = 5000, 10000
	case rate >= 32000:
		low, high = 4000, 8000
	}
	switch {
	case rate > 64000:
		offsets = 5
	case rate >= 44100:
		offsets = 4
	case rate >= 32000:
		offsets = 3
	case rate >= 24000:
		offsets = 2
	case rate >= 22050:
		offsets = 1
	}
	k0 := nint(float64(low)*128/float64(rate)) + startOffsets[offsets][h.start]
	k2 := 0
	switch h.stop {
	case 14, 15:
		k2 = k0 * (h.stop - 12)
	default:
		k2 = nint(float64(high) * 128 / float64(rate))
		for _, d := range steps(float64(k2), 64, 13)[:h.stop] {
			k2 += d
		}
	}
	k2 = min(k2, 64)
	most := 32
	switch {
	case rate <= 32000:
		most = 48
	case rate <= 44100:
		most = 35
	}
	if k0 <= 0 || k2 <= k0 || k2-k0 > most {
		return nil, errBands
	}
	var d []int
	if h.scale == 0 {
		size := h.alter + 1
		n := (k2 - k0) / 2 * 2
		if size == 2 {
			n = (k2 - k0 + 2) / 4 * 2
		}
		if n == 0 {
			return nil, errBands
		}
		for range n {
			d = append(d, size)
		}
		for i, left := 0, k2-k0-n*size; left != 0; i++ {
			if left < 0 {
				d[i%n]--
				left++
			} else {
				d[n-1-i%n]++
				left--
			}
		}
	} else {
		per, k1 := float64([]int{12, 10, 8}[h.scale-1]), k2
		if float64(k2)/float64(k0) > 2.2449 {
			k1 = 2 * k0
		}
		n := 2 * nint(per*math.Log2(float64(k1)/float64(k0))/2)
		if n <= 0 {
			return nil, errBands
		}
		d = steps(float64(k0), float64(k1), n)
		if k1 < k2 {
			if h.alter == 1 {
				per /= 1.3
			}
			n := 2 * nint(per*math.Log2(float64(k2)/float64(k1))/2)
			if n <= 0 {
				return nil, errBands
			}
			d2 := steps(float64(k1), float64(k2), n)
			if change := d[len(d)-1] - d2[0]; change > 0 { // they are not to shrink
				change = min(change, (d2[n-1]-d2[0])/2)
				d2[0] += change
				d2[n-1] -= change
				slices.Sort(d2)
			}
			d = append(d, d2...)
		}
	}
	out := []int{k0}
	for _, n := range d {
		if n <= 0 {
			return nil, errBands
		}
		out = append(out, out[len(out)-1]+n)
	}
	return out, nil
}

// bands works all tables out.
func (h sbrHeader) bands(rate int) (*sbrBands, error) {
	master, err := h.master(rate)
	if err != nil {
		return nil, err
	}
	if h.cross >= len(master)-1 {
		return nil, errBands
	}
	fine := master[h.cross:]
	b := &sbrBands{first: fine[0], count: fine[len(fine)-1] - fine[0]}
	if b.first > coreBands {
		return nil, errBands
	}
	n := len(fine) - 1
	coarse := []int{fine[0]}
	for k := 1; k <= (n+1)/2; k++ {
		coarse = append(coarse, fine[2*k-n&1])
	}
	b.res = [2][]int{coarse, fine}

	n = max(1, nint(float64(h.noise)*math.Log2(float64(b.first+b.count)/float64(b.first))))
	if n > 5 {
		return nil, errBands
	}
	b.noise = []int{coarse[0]}
	for k, i := 1, 0; k <= n; k++ {
		i += (len(coarse) - 1 - i) / (n + 1 - k)
		if coarse[i] == b.noise[k-1] {
			return nil, errBands
		}
		b.noise = append(b.noise, coarse[i])
	}

	// What is copied where (4.6.18.6.3).
	k0, end := master[0], b.first+b.count
	k := len(master) - 1
	if goal := nint(2.048e6 / float64(rate)); goal < end {
		for k = 0; master[k] < goal; k++ {
		}
	}
	top, to, at := k0, b.first, 0
	for tries := 0; at != end; tries++ {
		if tries > 2*len(master) {
			return nil, errBands
		}
		odd := 0
		for j := k; ; j-- {
			if j < 0 {
				return nil, errBands
			}
			at = master[j]
			if odd = (at + k0) & 1; at <= k0-1+top-odd {
				break
			}
		}
		if n := at - to; n > 0 {
			p := patch{k0 - odd - n, n}
			if p.from < 0 || len(b.patches) == 6 {
				return nil, errBands
			}
			b.patches = append(b.patches, p)
			top, to = at, at
		} else {
			top = b.first
		}
		if master[k]-at < 3 {
			k = len(master) - 1
		}
	}
	if n := len(b.patches); n > 1 && b.patches[n-1].count < 3 {
		b.patches = b.patches[:n-1]
	}
	if len(b.patches) == 0 {
		return nil, errBands
	}
	return b, nil
}

// limits gives the borders between which gains are limited together
// (4.6.18.3.2.3).
func (b *sbrBands) limits(mode int) []int {
	coarse := b.res[0]
	if mode == 0 {
		return []int{coarse[0], coarse[len(coarse)-1]}
	}
	per := [3]float64{1.2, 2, 3}[mode-1]
	borders := map[int]bool{}
	at := b.first
	borders[at] = true
	all := slices.Clone(coarse)
	for i, p := range b.patches {
		at += p.count
		borders[at] = true
		if i < len(b.patches)-1 {
			all = append(all, at)
		}
	}
	slices.Sort(all)
	for k := 1; k < len(all); {
		if math.Log2(float64(all[k])/float64(all[k-1]))*per >= 0.49 {
			k++
			continue
		}
		switch {
		case all[k] == all[k-1] || !borders[all[k]]:
			all = slices.Delete(all, k, k+1)
		case borders[all[k-1]]:
			k++
		default:
			all = slices.Delete(all, k-1, k)
			k = max(k, 1)
		}
	}
	return all
}
