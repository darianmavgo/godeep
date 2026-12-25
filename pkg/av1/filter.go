package av1

// smoothPlane filters the edges between the blocks of a plane: first all that
// go down, then those across. A block has one transform in each plane.
func (e *Encoder) smoothPlane(plane int, run func(int, func(int))) {
	p, stride := e.pic.p[plane], e.pic.stride[plane]
	sub := 0
	if plane > 0 {
		sub = e.pic.subX
	}
	step := 8 >> sub
	// The width of the filter between two blocks, by the smaller one's size.
	wide := func(a, b uint8) int {
		n := min(a, b)
		if plane == 0 {
			return [4]int{8, 14, 14, 14}[n]
		}
		if n == 0 && sub != 0 {
			return 4
		}
		return 6
	}
	run((e.rows+7)/8, func(part int) {
		for row := 8 * part; row < min(8*part+8, e.rows); row++ {
			line := e.infos[row*e.cols:][:e.cols]
			for col := 1; col < e.cols; col++ {
				if col&(1<<line[col].size-1) == 0 {
					e.smooth(p, row*step*stride+col*step, stride, 1, step, wide(line[col-1].size, line[col].size))
				}
			}
		}
	})
	run((e.cols+7)/8, func(part int) {
		for row := 1; row < e.rows; row++ {
			for col := 8 * part; col < min(8*part+8, e.cols); col++ {
				if b := e.infos[row*e.cols+col].size; row&(1<<b-1) == 0 {
					e.smooth(p, row*step*stride+col*step, 1, stride, step, wide(e.infos[(row-1)*e.cols+col].size, b))
				}
			}
		}
	})
}

func far(a, b, limit int32) bool { return a-b > limit || b-a > limit }

// smooth filters n lines of an edge, which are along apart. The samples of a
// line are by apart, and those from at on are after the edge.
func (e *Encoder) smooth(p []uint8, at, along, by, n, wide int) {
	level := int32(e.level)
	inner, outer, steep := max(level, 1), 2*(level+2)+max(level, 1), level>>4
	get := func(at int) int32 { return int32(p[at]) }
	for range n {
		p1, p0, q0, q1 := get(at-2*by), get(at-by), get(at), get(at+by)
		base := at
		at += along
		if far(p1, p0, inner) || far(q1, q0, inner) || 2*max(p0-q0, q0-p0)+max(p1-q1, q1-p1)>>1 > outer {
			continue
		}
		var p2, p3, q2, q3 int32
		flat := false
		if wide > 4 {
			p2, q2 = get(base-3*by), get(base+2*by)
			if far(p2, p1, inner) || far(q2, q1, inner) {
				continue
			}
			flat = !far(p2, p0, 1) && !far(p1, p0, 1) && !far(q1, q0, 1) && !far(q2, q0, 1)
		}
		if wide > 6 {
			p3, q3 = get(base-4*by), get(base+3*by)
			if far(p3, p2, inner) || far(q3, q2, inner) {
				continue
			}
			flat = flat && !far(p3, p0, 1) && !far(q3, q0, 1)
		}
		if flat && wide == 14 {
			p4, p5, p6 := get(base-5*by), get(base-6*by), get(base-7*by)
			q4, q5, q6 := get(base+4*by), get(base+5*by), get(base+6*by)
			if !far(p4, p0, 1) && !far(p5, p0, 1) && !far(p6, p0, 1) && !far(q4, q0, 1) && !far(q5, q0, 1) && !far(q6, q0, 1) {
				v := [14]int32{p6, p5, p4, p3, p2, p1, p0, q0, q1, q2, q3, q4, q5, q6}
				// The mean of 13 samples around, the nearest three twice.
				sum := 7*p6 + 2*p5 + 2*p4 + p3 + p2 + p1 + p0 + q0 + 8
				for i := 1; i < 13; i++ {
					p[base+(i-7)*by] = uint8(sum >> 4)
					sum += v[min(i+7, 13)] - v[max(i-6, 0)] + v[min(i+2, 13)] - v[i-1]
				}
				continue
			}
		}
		switch {
		case flat && wide > 6:
			p[base-3*by] = uint8((3*p3 + 2*p2 + p1 + p0 + q0 + 4) >> 3)
			p[base-2*by] = uint8((2*p3 + p2 + 2*p1 + p0 + q0 + q1 + 4) >> 3)
			p[base-by] = uint8((p3 + p2 + p1 + 2*p0 + q0 + q1 + q2 + 4) >> 3)
			p[base] = uint8((p2 + p1 + p0 + 2*q0 + q1 + q2 + q3 + 4) >> 3)
			p[base+by] = uint8((p1 + p0 + q0 + 2*q1 + q2 + 2*q3 + 4) >> 3)
			p[base+2*by] = uint8((p0 + q0 + q1 + 2*q2 + 3*q3 + 4) >> 3)
		case flat:
			p[base-2*by] = uint8((3*p2 + 2*p1 + 2*p0 + q0 + 4) >> 3)
			p[base-by] = uint8((p2 + 2*p1 + 2*p0 + 2*q0 + q1 + 4) >> 3)
			p[base] = uint8((p1 + 2*p0 + 2*q0 + 2*q1 + q2 + 4) >> 3)
			p[base+by] = uint8((p0 + 2*q0 + 2*q1 + 3*q2 + 4) >> 3)
		default:
			sharp := far(p1, p0, steep) || far(q1, q0, steep)
			d := int32(0)
			if sharp {
				d = clip(p1-q1, -128, 127)
			}
			d = clip(3*(q0-p0)+d, -128, 127)
			a, b := min(d+4, 127)>>3, min(d+3, 127)>>3
			p[base-by] = uint8(clip(p0+b, 0, 255))
			p[base] = uint8(clip(q0-a, 0, 255))
			if !sharp {
				a = (a + 1) >> 1
				p[base-2*by] = uint8(clip(p1+a, 0, 255))
				p[base+by] = uint8(clip(q1-a, 0, 255))
			}
		}
	}
}
