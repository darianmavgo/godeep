// Command orbit is a WASI program that raytraces frames onto stdout.
// godeep stores the compiled module in godeep.db and wazero runs it.
// The Stage page of the native UI shows the frames.
//
//	go generate godeep/apps/wasm
package main

import (
	"bufio"
	"encoding/binary"
	"math"
	"os"
)

const (
	width  = 320
	height = 180
)

func main() {
	out := bufio.NewWriterSize(os.Stdout, width*height*4+64)
	write := func(p []byte) {
		if _, err := out.Write(p); err != nil {
			os.Exit(0)
		}
	}
	write([]byte("ORBT"))
	var hdr [8]byte
	binary.LittleEndian.PutUint32(hdr[0:4], width)
	binary.LittleEndian.PutUint32(hdr[4:8], height)
	write(hdr[:])
	if err := out.Flush(); err != nil {
		os.Exit(0)
	}

	px := make([]byte, width*height*4)
	var num [4]byte
	for n := uint32(0); ; n++ {
		render(px, float64(n)*0.045)
		binary.LittleEndian.PutUint32(num[:], n)
		write(num[:])
		write(px)
		if err := out.Flush(); err != nil {
			os.Exit(0)
		}
	}
}

type v3 struct{ x, y, z float64 }

func (a v3) add(b v3) v3      { return v3{a.x + b.x, a.y + b.y, a.z + b.z} }
func (a v3) sub(b v3) v3      { return v3{a.x - b.x, a.y - b.y, a.z - b.z} }
func (a v3) mul(s float64) v3 { return v3{a.x * s, a.y * s, a.z * s} }
func (a v3) dot(b v3) float64 { return a.x*b.x + a.y*b.y + a.z*b.z }
func (a v3) norm() v3 {
	l := math.Sqrt(a.dot(a))
	if l == 0 {
		return a
	}
	return a.mul(1 / l)
}

func render(px []byte, t float64) {
	gold := v3{math.Sin(t) * 1.15, 0.15 + 0.18*math.Sin(t*1.7), math.Cos(t) * 1.15}
	blue := v3{math.Sin(t+2.1) * 1.55, -0.15, math.Cos(t+2.1) * 1.55}
	light := v3{math.Sin(t*1.3) * 2.4, 2.6, math.Cos(t*1.3) * 2.4}
	ro := v3{0, 0.85, 3.4}
	aspect := float64(width) / float64(height)
	const fov = 0.62
	i := 0
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			u := ((float64(x)+0.5)/float64(width)*2 - 1) * aspect * fov
			v := (1 - (float64(y)+0.5)/float64(height)*2) * fov
			rd := v3{u, v, -1}.norm()
			r, g, b := shade(ro, rd, gold, blue, light, 0)
			px[i] = sat(r * 255)
			px[i+1] = sat(g * 255)
			px[i+2] = sat(b * 255)
			px[i+3] = 255
			i += 4
		}
	}
}

func shade(ro, rd, gold, blue, light v3, depth int) (float64, float64, float64) {
	const floorY = -0.72
	best := 1e9
	kind := 0 // 1 gold, 2 blue, 3 floor
	var hit, n v3
	if t, ok := sphere(ro, rd, gold, 0.62); ok && t < best {
		best, kind = t, 1
		hit = ro.add(rd.mul(t))
		n = hit.sub(gold).norm()
	}
	if t, ok := sphere(ro, rd, blue, 0.38); ok && t < best {
		best, kind = t, 2
		hit = ro.add(rd.mul(t))
		n = hit.sub(blue).norm()
	}
	if rd.y < -1e-4 {
		t := (floorY - ro.y) / rd.y
		if t > 0.001 && t < best {
			best, kind = t, 3
			hit = ro.add(rd.mul(t))
			n = v3{0, 1, 0}
		}
	}
	if kind == 0 {
		k := rd.y*0.5 + 0.5
		return lerp(8, 90, k) / 255, lerp(12, 120, k) / 255, lerp(28, 170, k) / 255
	}
	l := light.sub(hit).norm()
	diff := n.dot(l)
	if diff < 0 {
		diff = 0
	}
	shadow := 1.0
	if blocked(hit, l, gold, blue, kind) {
		shadow = 0.22
	}
	spec := 0.0
	if diff > 0 {
		h := l.sub(rd).norm()
		spec = math.Pow(math.Max(n.dot(h), 0), 48)
	}
	var cr, cg, cb float64
	switch kind {
	case 1:
		cr, cg, cb = 0.95, 0.72, 0.28
	case 2:
		cr, cg, cb = 0.25, 0.55, 0.95
	default:
		fx := math.Floor(hit.x * 0.7)
		fz := math.Floor(hit.z * 0.7)
		if int(fx+fz)%2 == 0 {
			cr, cg, cb = 0.16, 0.17, 0.20
		} else {
			cr, cg, cb = 0.28, 0.30, 0.36
		}
	}
	lit := shadow * (0.18 + 0.82*diff)
	r := cr*lit + spec*shadow
	g := cg*lit + spec*shadow
	b := cb*lit + spec*shadow
	if kind == 1 && depth == 0 {
		ref := rd.sub(n.mul(2 * rd.dot(n)))
		rr, rg, rb := shade(hit.add(n.mul(0.01)), ref, gold, blue, light, 1)
		r = r*0.55 + rr*0.45
		g = g*0.55 + rg*0.45
		b = b*0.55 + rb*0.45
	}
	// Falloff so the floor fades into the dark instead of running forever.
	fog := best / 14
	if fog > 1 {
		fog = 1
	}
	r = r*(1-fog) + 8*fog/255
	g = g*(1-fog) + 12*fog/255
	b = b*(1-fog) + 28*fog/255
	return r, g, b
}

func sphere(ro, rd, c v3, r float64) (float64, bool) {
	oc := ro.sub(c)
	b := oc.dot(rd)
	h := b*b - oc.dot(oc) + r*r
	if h < 0 {
		return 0, false
	}
	s := math.Sqrt(h)
	t := -b - s
	if t < 0.001 {
		t = -b + s
	}
	if t < 0.001 {
		return 0, false
	}
	return t, true
}

func blocked(hit, l, gold, blue v3, kind int) bool {
	ro := hit.add(l.mul(0.02))
	if kind != 1 {
		if _, ok := sphere(ro, l, gold, 0.62); ok {
			return true
		}
	}
	if kind != 2 {
		if _, ok := sphere(ro, l, blue, 0.38); ok {
			return true
		}
	}
	return false
}

func lerp(a, b, t float64) float64 { return a + (b-a)*t }

func sat(v float64) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}
