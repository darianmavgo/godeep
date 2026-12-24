package jxl

// applyTransforms works out which channels a modular image is stored as.
func applyTransforms(h *groupHeader, list []*channel, most int) []*channel {
	check(len(h.transforms) <= 512, "there are too many transforms")
	palette := 0
	for _, t := range h.transforms {
		switch t.id {
		case transformRCT:
			alike(list, t.begin, 3)
		case transformPalette:
			alike(list, t.begin, t.count)
			n := t.colours + t.deltas
			palette += n * t.count
			check(palette <= most, "a palette is too large")
			list = append(list[:t.begin+1], list[t.begin+t.count:]...)
			list = append([]*channel{{w: n, h: t.count, meta: true}}, list...)
		case transformSqueeze:
			if len(t.squeezes) == 0 {
				t.squeezes = usualSqueezes(list)
			}
			for _, s := range t.squeezes {
				end := s.begin + s.count
				check(end <= len(list), "a transform has no channels")
				check(list[s.begin].meta == list[end-1].meta, "a transform mixes channels")
				check(!list[s.begin].meta || s.inPlace, "a transform mixes channels")
				at := len(list)
				if s.inPlace {
					at = end
				}
				rest := make([]*channel, 0, s.count)
				for i := s.begin; i < end; i++ {
					c := *list[i]
					check(c.w > 0 && c.h > 0 && c.hs <= 30 && c.vs <= 30, "a transform is broken")
					d := c
					c.pix, d.pix = nil, nil
					if s.horizontal {
						c.w = (c.w + 1) / 2
						d.w -= c.w
						if !c.meta {
							c.hs++
							d.hs++
						}
					} else {
						c.h = (c.h + 1) / 2
						d.h -= c.h
						if !c.meta {
							c.vs++
							d.vs++
						}
					}
					list[i] = &c
					rest = append(rest, &d)
				}
				list = append(list[:at:at], append(rest, list[at:]...)...)
				check(len(list) <= 1<<16, "there are too many channels")
			}
		}
	}
	return list
}

func alike(list []*channel, begin, n int) {
	check(begin+n <= len(list), "a transform has no channels")
	for _, c := range list[begin+1 : begin+n] {
		check(c.like(list[begin]), "a transform mixes channels")
	}
}

func usualSqueezes(list []*channel) (out []squeeze) {
	meta := 0
	for meta < len(list) && list[meta].meta {
		meta++
	}
	check(meta < len(list), "a transform has no channels")
	w, h, n := list[meta].w, list[meta].h, len(list)-meta
	if n > 2 && list[meta+1].w == w && list[meta+1].h == h {
		if w > 1 {
			out = append(out, squeeze{true, false, meta + 1, 2})
		}
		if h > 1 {
			out = append(out, squeeze{false, false, meta + 1, 2})
		}
	}
	add := func(horizontal bool, v *int) {
		if *v > 8 {
			out = append(out, squeeze{horizontal, true, meta, n})
			*v = (*v + 1) / 2
		}
	}
	if w <= h {
		add(false, &h)
	}
	for w > 8 || h > 8 {
		add(true, &w)
		add(false, &h)
	}
	return
}

// undoTransforms turns the stored channels into the image's own.
func undoTransforms(h *groupHeader, list []*channel, bitsPer uint) []*channel {
	for _, c := range list {
		c.alloc()
	}
	for i := len(h.transforms) - 1; i >= 0; i-- {
		t := h.transforms[i]
		switch t.id {
		case transformRCT:
			undoRCT(list[t.begin:t.begin+3], t.rct)
		case transformPalette:
			list = undoPalette(t, list, bitsPer)
		case transformSqueeze:
			for j := len(t.squeezes) - 1; j >= 0; j-- {
				s := t.squeezes[j]
				at := len(list) - s.count
				if s.inPlace {
					at = s.begin + s.count
				}
				for k := range s.count {
					c, d := list[s.begin+k], list[at+k]
					if s.horizontal {
						list[s.begin+k] = unsqueezeH(c, d)
					} else {
						list[s.begin+k] = unsqueezeV(c, d)
					}
				}
				list = append(list[:at], list[at+s.count:]...)
			}
		}
	}
	return list
}

func undoRCT(list []*channel, kind int) {
	op, order := kind%7, kind/7
	p0, p1, p2 := list[0].pix, list[1].pix, list[2].pix
	switch op {
	case 1:
		for i, v := range p0 {
			p2[i] += v
		}
	case 2:
		for i, v := range p0 {
			p1[i] += v
		}
	case 3:
		for i, v := range p0 {
			p1[i] += v
			p2[i] += v
		}
	case 4:
		for i, v := range p0 {
			p1[i] += (v + p2[i]) >> 1
		}
	case 5:
		for i, v := range p0 {
			p2[i] += v
			p1[i] += (v + p2[i]) >> 1
		}
	case 6:
		for i, y := range p0 {
			co, cg := p1[i], p2[i]
			y -= cg >> 1
			g := cg + y
			y -= co >> 1
			p0[i], p1[i], p2[i] = y+co, g, y
		}
	}
	out := [6][3]int{{0, 1, 2}, {1, 2, 0}, {2, 0, 1}, {0, 2, 1}, {1, 0, 2}, {2, 1, 0}}[order]
	list[out[0]].pix, list[out[1]].pix, list[out[2]].pix = p0, p1, p2
}

var deltaPalette = [72][3]int32{
	{0, 0, 0}, {4, 4, 4}, {11, 0, 0}, {0, 0, -13}, {0, -12, 0}, {-10, -10, -10}, {-18, -18, -18}, {-27, -27, -27},
	{-18, -18, 0}, {0, 0, -32}, {-32, 0, 0}, {-37, -37, -37}, {0, -32, -32}, {24, 24, 45}, {50, 50, 50}, {-45, -24, -24},
	{-24, -45, -45}, {0, -24, -24}, {-34, -34, 0}, {-24, 0, -24}, {-45, -45, -24}, {64, 64, 64}, {-32, 0, -32}, {0, -32, 0},
	{-32, 0, 32}, {-24, -45, -24}, {45, 24, 45}, {24, -24, -45}, {-45, -24, 24}, {80, 80, 80}, {64, 0, 0}, {0, 0, -64},
	{0, -64, -64}, {-24, -24, 45}, {96, 96, 96}, {64, 64, 0}, {45, -24, -24}, {34, -34, 0}, {112, 112, 112}, {24, -45, -45},
	{45, 45, -24}, {0, -32, 32}, {24, -24, 45}, {0, 96, 96}, {45, -24, 24}, {24, -45, -24}, {-24, -45, 24}, {0, -64, 0},
	{96, 0, 0}, {128, 128, 128}, {64, 0, 64}, {144, 144, 144}, {96, 96, 0}, {-36, -36, 36}, {45, -24, -45}, {45, -45, -24},
	{0, 0, -96}, {0, 128, 128}, {0, 96, 0}, {45, 24, -45}, {-128, 0, 0}, {24, -45, 24}, {-45, 24, -45}, {64, 0, -64},
	{64, -64, -64}, {96, 0, 96}, {45, -45, 24}, {24, 45, -45}, {64, 64, -64}, {128, 128, 0}, {0, 0, -128}, {-24, 45, -45},
}

// paletteColour returns a channel of a palette's colour. Numbers outside the
// palette stand for colours that every picture has.
func paletteColour(p *channel, index int32, c int, bitsPer uint) int32 {
	bitsPer = min(bitsPer, 24)
	switch {
	case index >= 0 && int(index) < p.w:
		return p.pix[c*p.w+int(index)]
	case c >= 3:
		return 0
	case index < 0:
		i := int(-(int64(index) + 1)) % 143
		v := deltaPalette[(i+1)>>1][c]
		if i&1 == 0 {
			v = -v
		}
		if bitsPer > 8 {
			v <<= bitsPer - 8
		}
		return v
	}
	scale := func(v int) int32 { return int32(v * (1<<bitsPer - 1) / 4) }
	i := int(index) - p.w
	if i < 64 {
		half := int32(1)
		if bitsPer > 3 {
			half = 1 << (bitsPer - 3)
		}
		return scale(i>>(2*c)%4) + half
	}
	i = (i - 64) % 125
	for range c {
		i /= 5
	}
	return scale(i % 5)
}

func undoPalette(t *transform, list []*channel, bitsPer uint) []*channel {
	p, in := list[0], list[t.begin+1]
	out := make([]*channel, t.count)
	for c := range out {
		o := *in
		o.pix = make([]int32, len(in.pix))
		out[c] = &o
		var row, up, up2 []int32
		var guess *weighted
		if t.predictor == predictWeighted {
			guess = newWeighted(t.wp, in.w)
		}
		for y := range in.h {
			from := in.row(y)
			row = o.row(y)
			if t.predictor == predictZero {
				for x, i := range from {
					// Without a predictor there are no deltas.
					row[x] = paletteColour(p, max(i, 0), c, bitsPer)
				}
				continue
			}
			for x, i := range from {
				v := paletteColour(p, i, c, bitsPer)
				delta := int(i) < t.deltas
				if delta || guess != nil {
					a := see(row, up, up2, x)
					told := int64(0)
					if guess != nil {
						told, _ = guess.predict(x, y, &a)
					}
					if delta {
						v = int32(predict(t.predictor, &a, told) + int64(v))
					}
				}
				row[x] = v
				if guess != nil {
					guess.learn(x, y, v)
				}
			}
			up, up2 = row, up
		}
	}
	rest := list[t.begin+2:]
	next := append([]*channel{}, list[1:t.begin+1]...)
	next = append(next, out...)
	return append(next, rest...)
}

// tendency says how much of a slope is to be expected between two halves.
func tendency(b, a, n int64) int64 {
	d := int64(0)
	if b >= a && a >= n {
		d = (4*b - 3*n - a + 6) / 12
		if d-d&1 > 2*(b-a) {
			d = 2*(b-a) + 1
		}
		if d+d&1 > 2*(a-n) {
			d = 2 * (a - n)
		}
	} else if b <= a && a <= n {
		d = (4*b - 3*n - a - 6) / 12
		if d+d&1 < 2*(b-a) {
			d = 2*(b-a) - 1
		}
		if d-d&1 < 2*(a-n) {
			d = 2 * (a - n)
		}
	}
	return d
}

func unsqueezeOne(avg, res, next, prev int32) (int32, int32) {
	d := int64(res) + tendency(int64(prev), int64(avg), int64(next))
	a := int64(avg) + d/2
	return int32(a), int32(a - d)
}

func unsqueezeH(c, d *channel) *channel {
	o := *c
	o.w += d.w
	if !o.meta {
		o.hs--
	}
	o.pix = make([]int32, o.w*o.h)
	for y := range o.h {
		avg, res, row := c.row(y), d.row(y), o.row(y)
		if len(avg) == 0 {
			continue
		}
		prev := avg[0]
		for x, r := range res {
			next := avg[x]
			if x+1 < len(avg) {
				next = avg[x+1]
			}
			row[2*x], row[2*x+1] = unsqueezeOne(avg[x], r, next, prev)
			prev = row[2*x+1]
		}
		if len(avg) > len(res) {
			row[o.w-1] = avg[len(avg)-1]
		}
	}
	return &o
}

func unsqueezeV(c, d *channel) *channel {
	o := *c
	o.h += d.h
	if !o.meta {
		o.vs--
	}
	o.pix = make([]int32, o.w*o.h)
	for y := range d.h {
		avg, res := c.row(y), d.row(y)
		next, prev := avg, avg
		if y+1 < c.h {
			next = c.row(y + 1)
		}
		if y > 0 {
			prev = o.row(2*y - 1)
		}
		one, two := o.row(2*y), o.row(2*y+1)
		for x := range avg {
			one[x], two[x] = unsqueezeOne(avg[x], res[x], next[x], prev[x])
		}
	}
	if c.h > d.h {
		copy(o.row(o.h-1), c.row(c.h-1))
	}
	return &o
}
