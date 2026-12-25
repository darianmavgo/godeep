package jxl

import "math/bits"

// Every number of a picture beyond its headers is stored as a token, in a code
// of the number's context, and some bits that follow. A stream has one set of
// codes for all its contexts: contexts share a code (cluster) where they are
// alike.

// hybrid says how a token and the bits after it make a number.
type hybrid struct {
	split    uint32 // smaller tokens are the number itself
	exponent uint32
	msb, lsb uint32
}

func readHybrid(b *bitReader, logAlphabet uint) hybrid {
	h := hybrid{exponent: b.read(ceilLog2(uint32(logAlphabet) + 1))}
	h.split = 1 << h.exponent
	if h.exponent != uint32(logAlphabet) {
		h.msb = b.read(ceilLog2(h.exponent + 1))
		check(h.msb <= h.exponent, "a number's code is broken")
		h.lsb = b.read(ceilLog2(h.exponent - h.msb + 1))
	}
	check(h.msb+h.lsb <= h.exponent, "a number's code is broken")
	return h
}

func (h *hybrid) read(b *bitReader, token uint32) uint32 {
	if token < h.split {
		return token
	}
	in := h.lsb + h.msb
	n := (h.exponent - in + (token-h.split)>>in) & 31
	low := token & (1<<h.lsb - 1)
	token >>= h.lsb
	hi := token&(1<<h.msb-1) | 1<<h.msb
	return (hi<<n|b.read(uint(n)))<<h.lsb | low
}

// ansBucket is one part of a code's table of 4096 states.
type ansBucket struct {
	symbol, cutoff uint8
	dist           uint16
	offset         uint16
	xor            uint16
}

const (
	ansBits  = 12
	ansTotal = 1 << ansBits
	ansEnd   = 0x130000 // what the state is after the last number
)

type prefixEntry struct {
	bits  uint8
	value uint16
}

// codes is what a stream's numbers are read with.
type codes struct {
	lz                   bool
	lzSymbol, lzLength   uint32
	lzUint               hybrid
	lzCluster            uint8
	clusters             []uint8 // of each context
	uints                []hybrid
	prefix               [][]prefixEntry
	ans                  []ansBucket
	logAlphabet, logSize uint
	single               []int32 // the only symbol of a cluster, or -1
}

func readCodes(b *bitReader, contexts int, allowLZ bool) *codes {
	c := &codes{lz: b.bool()}
	if c.lz {
		check(allowLZ, "copies aren't allowed here")
		c.lzSymbol = b.u32(val(224), val(512), val(4096), plus(15, 8))
		c.lzLength = b.u32(val(3), val(4), plus(2, 5), plus(8, 9))
		c.lzUint = readHybrid(b, 8)
		contexts++
	}
	if contexts > 1 {
		c.clusters = readClusters(b, contexts)
	} else {
		c.clusters = []uint8{0}
	}
	n := 0
	for _, v := range c.clusters {
		n = max(n, int(v)+1)
	}
	if c.lz {
		c.lzCluster = c.clusters[contexts-1]
	}
	prefix := b.bool()
	c.logAlphabet = 15
	if !prefix {
		c.logAlphabet = uint(b.read(2)) + 5
	}
	c.uints = make([]hybrid, n)
	for i := range c.uints {
		c.uints[i] = readHybrid(b, c.logAlphabet)
	}
	b.done()
	c.single = make([]int32, n)
	if prefix {
		sizes := make([]int, n)
		for i := range sizes {
			sizes[i] = 1
			if b.bool() {
				k := uint(b.read(4))
				sizes[i] = 1 + 1<<k + int(b.read(k))
			}
			check(sizes[i] < 1<<15, "a code has too many symbols")
		}
		c.prefix = make([][]prefixEntry, n)
		for i := range c.prefix {
			c.prefix[i] = readPrefix(b, sizes[i])
			b.done()
			c.single[i] = -1
			if e := c.prefix[i][0]; e.bits == 0 {
				c.single[i] = int32(e.value)
			}
		}
		return c
	}
	c.logSize = ansBits - c.logAlphabet
	c.ans = make([]ansBucket, n<<c.logAlphabet)
	for i := range n {
		c.single[i] = readANS(b, c.logAlphabet, c.ans[i<<c.logAlphabet:(i+1)<<c.logAlphabet])
		b.done()
	}
	return c
}

func readClusters(b *bitReader, contexts int) []uint8 {
	m := make([]uint8, contexts)
	if b.bool() {
		if n := uint(b.read(2)); n > 0 {
			for i := range m {
				m[i] = uint8(b.read(n))
			}
		}
	} else {
		front := b.bool()
		c := readCodes(b, 1, contexts > 2)
		r := newReader(c, b, 0)
		for i := range m {
			v := r.read(b, 0)
			check(v < 256, "a code's number is too large")
			m[i] = uint8(v)
		}
		r.end(b)
		if front {
			var order [256]uint8
			for i := range order {
				order[i] = uint8(i)
			}
			for i, at := range m {
				v := order[at]
				copy(order[1:int(at)+1], order[:at])
				order[0] = v
				m[i] = v
			}
		}
	}
	b.done()
	var used [256]bool
	top := 0
	for _, v := range m {
		used[v] = true
		top = max(top, int(v))
	}
	for i := range top {
		check(used[i], "a code isn't used")
	}
	return m
}

// prefix codes ---------------------------------------------------------------

const prefixRoot = 8

func readPrefix(b *bitReader, size int) []prefixEntry {
	if size == 1 {
		return make([]prefixEntry, 1<<prefixRoot)
	}
	skip := int(b.read(2))
	if skip == 1 {
		return simplePrefix(b, size)
	}
	order := [18]uint8{1, 2, 3, 4, 0, 5, 17, 6, 16, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	lens := [16]uint{2, 2, 2, 3, 2, 2, 2, 4, 2, 2, 2, 3, 2, 2, 2, 4}
	vals := [16]uint8{0, 4, 3, 2, 0, 4, 3, 1, 0, 4, 3, 2, 0, 4, 3, 5}
	var first [18]uint8
	space, n := 32, 0
	for i := skip; i < 18 && space > 0; i++ {
		at := b.peek(4)
		b.skip(lens[at])
		v := vals[at]
		first[order[i]] = v
		if v != 0 {
			space -= 32 >> v
			n++
		}
	}
	check(n == 1 || space == 0, "a prefix code is broken")
	table := buildPrefix(5, first[:])
	out := make([]uint8, size)
	space = 1 << 15
	symbol, repeat := 0, 0
	last, repeated := uint8(8), uint8(0)
	for symbol < size && space > 0 {
		e := table[b.peek(5)]
		b.skip(uint(e.bits))
		l := uint8(e.value)
		if l < 16 {
			repeat = 0
			out[symbol] = l
			symbol++
			if l != 0 {
				last = l
				space -= 32768 >> l
			}
			continue
		}
		extra := uint(l - 14)
		fresh := uint8(0)
		if l == 16 {
			fresh = last
		}
		if repeated != fresh {
			repeat, repeated = 0, fresh
		}
		old := repeat
		if repeat > 0 {
			repeat = (repeat - 2) << extra
		}
		repeat += int(b.read(extra)) + 3
		more := repeat - old
		check(symbol+more <= size, "a prefix code is broken")
		for i := range more {
			out[symbol+i] = repeated
		}
		symbol += more
		if repeated != 0 {
			space -= more << (15 - repeated)
		}
	}
	check(space == 0, "a prefix code is broken")
	return buildPrefix(prefixRoot, out)
}

func simplePrefix(b *bitReader, size int) []prefixEntry {
	n := int(b.read(2)) + 1
	var s [4]uint16
	for i := range n {
		v := b.read(ceilLog2(uint32(size)))
		check(int(v) < size, "a prefix code is broken")
		s[i] = uint16(v)
		for _, o := range s[:i] {
			check(o != s[i], "a prefix code is broken")
		}
	}
	lens := [4]uint8{0, 0, 0, 0}
	switch {
	case n == 2:
		lens = [4]uint8{1, 1}
	case n == 3:
		lens = [4]uint8{1, 2, 2}
	case n == 4 && b.bool():
		lens = [4]uint8{1, 2, 3, 3}
	case n == 4:
		lens = [4]uint8{2, 2, 2, 2}
	}
	if n == 1 {
		t := make([]prefixEntry, 1<<prefixRoot)
		for i := range t {
			t[i].value = s[0]
		}
		return t
	}
	all := make([]uint8, size)
	for i := range n {
		all[s[i]] = lens[i]
	}
	return buildPrefix(prefixRoot, all)
}

// buildPrefix makes the table of a prefix code: entries for the next root bits,
// and where a code is longer, further tables that the first one points to.
func buildPrefix(root int, lens []uint8) []prefixEntry {
	var counts, offset [17]int
	for _, l := range lens {
		counts[l]++
	}
	longest, sum := 1, 0
	for l := 1; l <= 15; l++ {
		offset[l] = sum
		if counts[l] != 0 {
			sum += counts[l]
			longest = l
		}
	}
	sorted := make([]uint16, len(lens))
	for s, l := range lens {
		if l != 0 {
			sorted[offset[l]] = uint16(s)
			offset[l]++
		}
	}
	table := make([]prefixEntry, 1<<root)
	if sum <= 1 {
		for i := range table {
			table[i].value = sorted[0]
		}
		return table
	}
	code, at := uint32(0), 0
	prev := 1
	low, sub, subBits := -1, 0, 0
	for l := 1; l <= longest; l++ {
		code <<= uint(l - prev)
		prev = l
		for n := counts[l]; n > 0; n-- {
			key := int(bits.Reverse32(code) >> (32 - uint(l)))
			e := prefixEntry{uint8(l), sorted[at]}
			at++
			if l <= root {
				for i := key; i < 1<<root; i += 1 << l {
					table[i] = e
				}
				code++
				continue
			}
			if key&(1<<root-1) != low {
				low = key & (1<<root - 1)
				subBits = l - root
				for left, k := 1<<subBits, l; k < 15; {
					c := counts[k]
					if k == l {
						c = n
					}
					left -= c
					if left <= 0 {
						break
					}
					k++
					subBits++
					left <<= 1
				}
				sub = len(table)
				table = append(table, make([]prefixEntry, 1<<subBits)...)
				table[low] = prefixEntry{uint8(root + subBits), uint16(sub - low)}
			}
			e.bits = uint8(l - root)
			for i := key >> root; i < 1<<subBits; i += 1 << (l - root) {
				table[sub+i] = e
			}
			code++
		}
	}
	return table
}

func readSymbol(b *bitReader, t []prefixEntry) uint32 {
	at := int(b.peek(15))
	i := at & (1<<prefixRoot - 1)
	e := t[i]
	if e.bits > prefixRoot {
		b.skip(prefixRoot)
		e = t[i+int(e.value)+at>>prefixRoot&(1<<(e.bits-prefixRoot)-1)]
	}
	b.skip(uint(e.bits))
	return uint32(e.value)
}

// arithmetic codes -----------------------------------------------------------

func readU8(b *bitReader) int {
	if !b.bool() {
		return 0
	}
	n := uint(b.read(3))
	return 1<<n + int(b.read(n))
}

// countLog reads how many bits a symbol's share has: a code of 3 to 7 bits.
func countLog(b *bitReader) int {
	at := b.peek(7)
	n, v := uint(3), 0
	switch at & 7 {
	case 0:
		v = 10
	case 2:
		v = 7
	case 4:
		v = 6
	case 5:
		v = 8
	case 6:
		v = 9
	default:
		n = 4
		switch at & 15 {
		case 3:
			v = 3
		case 7:
			v = 5
		case 9:
			v = 4
		case 11:
			v = 1
		case 15:
			v = 2
		default:
			switch {
			case at&31 == 17:
				n, v = 5, 0
			case at&63 == 33:
				n, v = 6, 11
			case at == 65:
				n, v = 7, 13
			default:
				n, v = 7, 12
			}
		}
	}
	b.skip(n)
	return v
}

const ansRepeat = ansBits + 1

// readANS reads one code's shares into its table and returns its only symbol,
// or -1.
func readANS(b *bitReader, logAlphabet uint, out []ansBucket) int32 {
	size := len(out)
	var store [256]uint16
	dist := store[:size]
	alphabet := 0
	if b.bool() {
		if b.bool() {
			v0, v1 := readU8(b), readU8(b)
			check(v0 != v1 && max(v0, v1) < size, "an arithmetic code is broken")
			p := b.read(ansBits)
			dist[v0], dist[v1] = uint16(p), uint16(ansTotal-p)
			alphabet = max(v0, v1) + 1
		} else {
			v := readU8(b)
			check(v < size, "an arithmetic code is broken")
			dist[v] = ansTotal
			alphabet = v + 1
		}
	} else if b.bool() {
		alphabet = readU8(b) + 1
		check(alphabet <= size, "an arithmetic code is broken")
		for i := range alphabet {
			dist[i] = uint16(ansTotal / alphabet)
			if i < ansTotal%alphabet {
				dist[i]++
			}
		}
	} else {
		alphabet = readShares(b, dist)
	}
	b.done()
	per := uint16(1) << (ansBits - logAlphabet)
	for i, d := range dist {
		if d == ansTotal {
			for j := range out {
				out[j] = ansBucket{symbol: uint8(i), dist: dist[j], offset: per * uint16(j), xor: dist[j] ^ ansTotal}
			}
			return int32(i)
		}
	}
	// Every part of the table holds one symbol of its own and the rest of a
	// more frequent one.
	var cutoff, offset [256]uint16
	var symbol [256]uint16
	var under, over []int
	for i, d := range dist {
		cutoff[i] = d
		if i < alphabet {
			symbol[i] = uint16(i)
		}
		if d < per {
			under = append(under, i)
		} else if d > per {
			over = append(over, i)
		}
	}
	for len(under) > 0 && len(over) > 0 {
		o, u := over[len(over)-1], under[len(under)-1]
		over, under = over[:len(over)-1], under[:len(under)-1]
		cutoff[o] -= per - cutoff[u]
		symbol[u] = uint16(o)
		offset[u] = cutoff[o]
		if cutoff[o] < per {
			under = append(under, o)
		} else if cutoff[o] > per {
			over = append(over, o)
		}
	}
	check(len(under) == 0 && len(over) == 0, "an arithmetic code is broken")
	for i := range out {
		if cutoff[i] == per {
			out[i] = ansBucket{dist: dist[i], symbol: uint8(i)}
			continue
		}
		out[i] = ansBucket{
			dist: dist[i], symbol: uint8(symbol[i]), offset: offset[i] - cutoff[i],
			cutoff: uint8(cutoff[i]), xor: dist[i] ^ dist[symbol[i]],
		}
	}
	return -1
}

func readShares(b *bitReader, dist []uint16) int {
	n := uint(0)
	for n < 3 && b.bool() {
		n++
	}
	shift := int(b.read(n)) + 1<<n - 1
	check(shift <= 13, "an arithmetic code is broken")
	alphabet := readU8(b) + 3
	check(alphabet <= len(dist), "an arithmetic code is broken")
	type span struct{ from, to int }
	var spans []span
	most, rest := -1, -1
	for i := 0; i < alphabet; {
		v := countLog(b)
		dist[i] = uint16(v)
		if v == ansRepeat {
			k := readU8(b) + 4
			check(i+k <= alphabet, "an arithmetic code is broken")
			spans = append(spans, span{i, i + k})
			i += k
			continue
		}
		if v > most {
			most, rest = v, i
		}
		i++
	}
	check(rest >= 0 && (rest+1 >= len(dist) || dist[rest+1] != ansRepeat), "an arithmetic code is broken")
	sum, prev := 0, uint16(0)
	for i := 0; i < len(dist); i++ {
		if len(spans) > 0 && spans[0].from == i {
			for ; i < spans[0].to; i++ {
				dist[i] = prev
				sum += int(prev)
			}
			spans = spans[1:]
			check(sum < ansTotal, "an arithmetic code is broken")
			i--
			continue
		}
		if dist[i] == 0 || i == rest {
			prev = 0
			continue
		}
		if dist[i] > 1 {
			zeros := int(dist[i]) - 1
			k := min(max(shift-(ansBits-zeros)>>1, 0), zeros)
			dist[i] = uint16(1<<zeros + int(b.read(uint(k)))<<(zeros-k))
		}
		prev = dist[i]
		sum += int(prev)
		check(sum < ansTotal, "an arithmetic code is broken")
	}
	dist[rest] = uint16(ansTotal - sum)
	return alphabet
}

// reading --------------------------------------------------------------------

// reader reads a stream's numbers.
type reader struct {
	c      *codes
	state  uint32
	width  uint32 // of the picture, for copies from the rows above
	window []uint32
	copies uint32
	from   uint32
	count  uint32
}

const lzWindow = 1 << 20

func newReader(c *codes, b *bitReader, width int) *reader {
	r := &reader{c: c, state: ansEnd, width: uint32(width)}
	if c.prefix == nil {
		r.state = b.read(32)
	}
	return r
}

func (r *reader) token(b *bitReader, cluster uint8) uint32 {
	c := r.c
	if c.prefix != nil {
		return readSymbol(b, c.prefix[cluster])
	}
	at := r.state & (ansTotal - 1)
	i, pos := at>>c.logSize, at&(1<<c.logSize-1)
	e := &c.ans[uint32(cluster)<<c.logAlphabet|i]
	dist := uint32(e.dist)
	if pos >= uint32(e.cutoff) {
		dist ^= uint32(e.xor)
		pos = uint32(e.offset) + pos
		i = uint32(e.symbol)
	}
	r.state = (r.state>>ansBits)*dist + pos
	if r.state < 1<<16 {
		r.state = r.state<<16 | b.read(16)
	}
	return i
}

// read returns the next number of a context.
func (r *reader) read(b *bitReader, context int) uint32 {
	return r.cluster(b, r.c.clusters[context])
}

func (r *reader) signed(b *bitReader, context int) int32 { return unsign(r.read(b, context)) }

func (r *reader) cluster(b *bitReader, cluster uint8) uint32 {
	c := r.c
	if !c.lz {
		return c.uints[cluster].read(b, r.token(b, cluster))
	}
	if r.copies == 0 {
		t := r.token(b, cluster)
		if t < c.lzSymbol {
			return r.push(c.uints[cluster].read(b, t))
		}
		check(r.count > 0, "a copy has nothing to copy")
		n := c.lzUint.read(b, t-c.lzSymbol)
		check(n <= 1<<32-1-c.lzLength, "a copy is too long")
		n += c.lzLength
		d := c.uints[c.lzCluster].read(b, r.token(b, c.lzCluster))
		if r.width != 0 {
			if d >= 120 {
				d -= 120
			} else {
				s := lzNear[d]
				d = uint32(max(int64(r.width)*int64(s[1])+int64(s[0])-1, 0))
			}
		}
		d = min(min(d, lzWindow-1)+1, r.count)
		r.from = r.count - d
		r.copies = n
	}
	v := r.window[r.from&(lzWindow-1)]
	r.from++
	r.copies--
	return r.push(v)
}

func (r *reader) push(v uint32) uint32 {
	if at := r.count & (lzWindow - 1); int(at) < len(r.window) {
		r.window[at] = v
	} else {
		r.window = append(r.window, v)
	}
	r.count++
	return v
}

// end checks that the stream ended as it should.
func (r *reader) end(b *bitReader) {
	b.done()
	check(r.state == ansEnd, "the numbers' checksum is wrong")
}

// lzNear are the distances of copies from close by: columns and rows.
var lzNear = [120][2]int8{
	{0, 1}, {1, 0}, {1, 1}, {-1, 1}, {0, 2}, {2, 0}, {1, 2}, {-1, 2}, {2, 1}, {-2, 1},
	{2, 2}, {-2, 2}, {0, 3}, {3, 0}, {1, 3}, {-1, 3}, {3, 1}, {-3, 1}, {2, 3}, {-2, 3},
	{3, 2}, {-3, 2}, {0, 4}, {4, 0}, {1, 4}, {-1, 4}, {4, 1}, {-4, 1}, {3, 3}, {-3, 3},
	{2, 4}, {-2, 4}, {4, 2}, {-4, 2}, {0, 5}, {3, 4}, {-3, 4}, {4, 3}, {-4, 3}, {5, 0},
	{1, 5}, {-1, 5}, {5, 1}, {-5, 1}, {2, 5}, {-2, 5}, {5, 2}, {-5, 2}, {4, 4}, {-4, 4},
	{3, 5}, {-3, 5}, {5, 3}, {-5, 3}, {0, 6}, {6, 0}, {1, 6}, {-1, 6}, {6, 1}, {-6, 1},
	{2, 6}, {-2, 6}, {6, 2}, {-6, 2}, {4, 5}, {-4, 5}, {5, 4}, {-5, 4}, {3, 6}, {-3, 6},
	{6, 3}, {-6, 3}, {0, 7}, {7, 0}, {1, 7}, {-1, 7}, {5, 5}, {-5, 5}, {7, 1}, {-7, 1},
	{4, 6}, {-4, 6}, {6, 4}, {-6, 4}, {2, 7}, {-2, 7}, {7, 2}, {-7, 2}, {3, 7}, {-3, 7},
	{7, 3}, {-7, 3}, {5, 6}, {-5, 6}, {6, 5}, {-6, 5}, {8, 0}, {4, 7}, {-4, 7}, {7, 4},
	{-7, 4}, {8, 1}, {8, 2}, {6, 6}, {-6, 6}, {8, 3}, {5, 7}, {-5, 7}, {7, 5}, {-7, 5},
	{8, 4}, {6, 7}, {-6, 7}, {7, 6}, {-7, 6}, {8, 5}, {7, 7}, {-7, 7}, {8, 6}, {8, 7},
}

// permutation reads an order of size things, the first skip of which stay.
func permutation(b *bitReader, r *reader, size, skip int) []int {
	ctx := func(v uint32) int { return int(min(ceilLog2(v+1), 7)) }
	end := int(r.read(b, ctx(uint32(size))))
	check(end >= 0 && end <= size-skip, "an order is broken")
	lehmer := make([]uint32, end)
	prev := uint32(0)
	for i := range lehmer {
		lehmer[i] = r.read(b, ctx(prev))
		prev = lehmer[i]
		check(int64(prev) < int64(size-skip-i), "an order is broken")
		if i&255 == 0 {
			b.done()
		}
	}
	// A tree of counts finds the nth thing that is left.
	n := size - skip
	full := 1
	for full < n {
		full <<= 1
	}
	tree := make([]int32, full+1)
	for i := 1; i <= full; i++ {
		tree[i] = int32(i & -i)
	}
	out := make([]int, size)
	for i := range skip {
		out[i] = i
	}
	for i := range n {
		rank := int32(1)
		if i < end {
			rank += int32(lehmer[i])
		}
		at := 0
		for bit := full; bit != 0; bit >>= 1 {
			if at+bit <= full && tree[at+bit] < rank {
				at += bit
				rank -= tree[at]
			}
		}
		out[skip+i] = skip + at
		for j := at + 1; j <= full; j += j & -j {
			tree[j]--
		}
	}
	return out
}
