// Packing and hashes, written the way libraries write them.
const LBASE = [3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258];
const LEXTRA = [0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0];
const DBASE = [1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577];
const DEXTRA = [0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13];
const ORDER = [16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15];

// table maps 15 bits to a symbol << 4 | its length.
function table(lens, n) {
	const count = new Uint16Array(16), next = new Uint16Array(16), t = new Int32Array(1 << 15);
	for (let i = 0; i < n; i++) count[lens[i]]++;
	count[0] = 0;
	for (let i = 1, c = 0; i < 16; i++) { c = (c + count[i - 1]) << 1; next[i] = c }
	for (let i = 0; i < n; i++) {
		const l = lens[i];
		if (!l) continue;
		let c = next[l]++, r = 0;
		for (let k = 0; k < l; k++) { r = r << 1 | c & 1; c >>>= 1 }
		for (; r < 1 << 15; r += 1 << l) t[r] = i << 4 | l;
	}
	return t;
}

// The inner loop has two ways in and jumps out of loops in it, as in zlib.
function codes(st, lt, dt) {
	const src = st.src, end = src.length;
	let out = st.out, hold = st.hold, bits = st.bits, pos = st.pos, at = st.at, e, n, d;
	top:
	do {
		if (at + 300 > out.length) { const o = new Uint8Array(out.length * 2); o.set(out); out = st.out = o }
		if (bits < 15) {
			hold += (pos < end ? src[pos] : 0) << bits; pos++; bits += 8;
			hold += (pos < end ? src[pos] : 0) << bits; pos++; bits += 8;
		}
		e = lt[hold & 32767];
		dolen:
		for (;;) {
			n = e & 15;
			if (n === 0) throw new Error("invalid code");
			hold >>>= n; bits -= n; e >>>= 4;
			if (e < 256) { out[at++] = e; break }
			if (e === 256) break top;
			e -= 257;
			n = LEXTRA[e];
			let len = LBASE[e];
			if (n) {
				if (bits < n) { hold += (pos < end ? src[pos] : 0) << bits; pos++; bits += 8 }
				len += hold & (1 << n) - 1; hold >>>= n; bits -= n;
			}
			if (bits < 15) {
				hold += (pos < end ? src[pos] : 0) << bits; pos++; bits += 8;
				hold += (pos < end ? src[pos] : 0) << bits; pos++; bits += 8;
			}
			e = dt[hold & 32767];
			dodist:
			for (;;) {
				n = e & 15;
				if (n === 0) throw new Error("invalid distance code");
				hold >>>= n; bits -= n; e >>>= 4;
				n = DEXTRA[e]; d = DBASE[e];
				if (bits < n) {
					hold += (pos < end ? src[pos] : 0) << bits; pos++; bits += 8;
					if (bits < n) { hold += (pos < end ? src[pos] : 0) << bits; pos++; bits += 8 }
				}
				d += hold & (1 << n) - 1; hold >>>= n; bits -= n;
				if (d > at) throw new Error("invalid distance too far back");
				let from = at - d;
				while (len > 2) { out[at++] = out[from++]; out[at++] = out[from++]; out[at++] = out[from++]; len -= 3 }
				if (len) { out[at++] = out[from++]; if (len > 1) out[at++] = out[from++] }
				break dodist;
			}
			break dolen;
		}
	} while (true);
	st.hold = hold; st.bits = bits; st.pos = pos; st.at = at;
}

function inflate(src) {
	const st = {src, pos: 0, hold: 0, bits: 0, out: new Uint8Array(1024), at: 0};
	const get = (n) => {
		while (st.bits < n) { st.hold |= (st.pos < src.length ? src[st.pos] : 0) << st.bits; st.pos++; st.bits += 8 }
		const v = st.hold & (1 << n) - 1; st.hold >>>= n; st.bits -= n;
		return v;
	};
	for (let last = 0; !last;) {
		last = get(1);
		const type = get(2), lens = new Uint8Array(320);
		if (type === 0) {
			get(st.bits & 7);
			const n = get(8) | get(8) << 8; get(8); get(8);
			while (st.at + n > st.out.length) { const o = new Uint8Array(st.out.length * 2); o.set(st.out); st.out = o }
			for (let i = 0; i < n; i++) st.out[st.at++] = get(8);
			continue;
		}
		let nl = 288, nd = 30;
		if (type === 1) {
			for (let i = 0; i < 288; i++) lens[i] = i < 144 ? 8 : i < 256 ? 9 : i < 280 ? 7 : 8;
			codes(st, table(lens, 288), table(new Uint8Array(30).fill(5), 30));
			continue;
		}
		nl = get(5) + 257; nd = get(5) + 1;
		const nc = get(4) + 4, cl = new Uint8Array(19);
		for (let i = 0; i < nc; i++) cl[ORDER[i]] = get(3);
		const ct = table(cl, 19);
		for (let i = 0; i < nl + nd;) {
			while (st.bits < 15) { st.hold |= (st.pos < src.length ? src[st.pos] : 0) << st.bits; st.pos++; st.bits += 8 }
			const e = ct[st.hold & 32767], s = e >> 4;
			st.hold >>>= e & 15; st.bits -= e & 15;
			if (s < 16) { lens[i++] = s; continue }
			let v = 0, n;
			switch (s) {
			case 16: v = lens[i - 1]; n = 3 + get(2); break;
			case 17: n = 3 + get(3); break;
			default: n = 11 + get(7);
			}
			while (n--) lens[i++] = v;
		}
		codes(st, table(lens.subarray(0, nl), nl), table(lens.subarray(nl, nl + nd), nd));
	}
	return st.out.slice(0, st.at);
}

// deflate packs with the fixed codes.
function deflate(src) {
	const out = []; let hold = 0, bits = 0;
	const put = (v, n) => { hold |= v << bits; bits += n; while (bits >= 8) { out.push(hold & 255); hold >>>= 8; bits -= 8 } };
	const code = (c, n) => { let r = 0; for (let i = 0; i < n; i++) { r = r << 1 | c & 1; c >>>= 1 } put(r, n) };
	const lit = (s) => s < 144 ? code(48 + s, 8) : s < 256 ? code(256 + s, 9) : s < 280 ? code(s - 256, 7) : code(s - 88, 8);
	const head = new Int32Array(1 << 12).fill(-1), prev = new Int32Array(src.length);
	put(1, 1); put(1, 2);
	for (let i = 0; i < src.length;) {
		let best = 0, dist = 0;
		if (i + 2 < src.length) {
			const h = Math.imul(src[i] | src[i + 1] << 8 | src[i + 2] << 16, 0x9E3779B1) >>> 20;
			for (let j = head[h], tries = 16; j >= 0 && i - j <= 32768 && tries-- > 0; j = prev[j]) {
				let n = 0;
				while (n < 258 && i + n < src.length && src[i + n] === src[j + n]) n++;
				if (n > best) { best = n; dist = i - j }
			}
			prev[i] = head[h]; head[h] = i;
		}
		if (best < 3) { lit(src[i++]); continue }
		let k = 28; while (LBASE[k] > best) k--;
		lit(257 + k); put(best - LBASE[k], LEXTRA[k]);
		k = 29; while (DBASE[k] > dist) k--;
		code(k, 5); put(dist - DBASE[k], DEXTRA[k]);
		i += best;
	}
	lit(256); if (bits) put(0, 8 - bits);
	return new Uint8Array(out);
}

function crc32(b) {
	const t = new Uint32Array(256);
	for (let n = 0; n < 256; n++) { let c = n; for (let k = 0; k < 8; k++) c = c & 1 ? 0xEDB88320 ^ c >>> 1 : c >>> 1; t[n] = c }
	let c = -1;
	for (let i = 0; i < b.length; i++) c = t[(c ^ b[i]) & 255] ^ c >>> 8;
	return (c ^ -1) >>> 0;
}

function adler32(b) {
	let s1 = 1, s2 = 0;
	for (let i = 0, left = b.length, n; left !== 0; left -= n) {
		n = left > 2000 ? 2000 : left;
		let k = n;
		do { s1 = s1 + b[i++] | 0; s2 = s2 + s1 | 0 } while (--k);
		s1 %= 65521; s2 %= 65521;
	}
	return (s1 | s2 << 16) >>> 0;
}

const hex = (w, little) => Array.from(w, (x) => { x >>>= 0; if (little) x = (x << 24 | (x & 0xff00) << 8 | x >>> 8 & 0xff00 | x >>> 24) >>> 0; return x.toString(16).padStart(8, "0") }).join("");

function padded(b, little) {
	const m = new Uint8Array((b.length + 72) >> 6 << 6), v = new DataView(m.buffer);
	m.set(b); m[b.length] = 128;
	v.setUint32(m.length - (little ? 8 : 4), b.length << 3, little);
	return v;
}

function md5(b) {
	const m = padded(b, true), S = [7, 12, 17, 22, 5, 9, 14, 20, 4, 11, 16, 23, 6, 10, 15, 21];
	const K = Array.from({length: 64}, (_, i) => Math.floor(Math.abs(Math.sin(i + 1)) * 4294967296) | 0);
	let a0 = 0x67452301, b0 = 0xefcdab89 | 0, c0 = 0x98badcfe | 0, d0 = 0x10325476;
	for (let o = 0; o < m.byteLength; o += 64) {
		let a = a0, b = b0, c = c0, d = d0;
		for (let i = 0; i < 64; i++) {
			let f, g;
			switch (i >> 4) {
			case 0: f = b & c | ~b & d; g = i; break;
			case 1: f = d & b | ~d & c; g = 5 * i + 1 & 15; break;
			case 2: f = b ^ c ^ d; g = 3 * i + 5 & 15; break;
			default: f = c ^ (b | ~d); g = 7 * i & 15;
			}
			f = f + a + K[i] + m.getInt32(o + g * 4, true) | 0;
			a = d; d = c; c = b;
			const s = S[(i >> 4) * 4 + (i & 3)];
			b = b + (f << s | f >>> 32 - s) | 0;
		}
		a0 = a0 + a | 0; b0 = b0 + b | 0; c0 = c0 + c | 0; d0 = d0 + d | 0;
	}
	return hex([a0, b0, c0, d0], true);
}

function sha1(b) {
	const m = padded(b, false), w = new Int32Array(80), h = [0x67452301, 0xEFCDAB89, 0x98BADCFE, 0x10325476, 0xC3D2E1F0];
	for (let o = 0; o < m.byteLength; o += 64) {
		let [a, b, c, d, e] = h;
		for (let i = 0; i < 80; i++) {
			if (i < 16) w[i] = m.getInt32(o + i * 4);
			else { const x = w[i - 3] ^ w[i - 8] ^ w[i - 14] ^ w[i - 16]; w[i] = x << 1 | x >>> 31 }
			const f = i < 20 ? (b & c | ~b & d) + 0x5A827999 : i < 40 ? (b ^ c ^ d) + 0x6ED9EBA1 : i < 60 ? (b & c | b & d | c & d) + 0x8F1BBCDC : (b ^ c ^ d) + 0xCA62C1D6;
			const t = (a << 5 | a >>> 27) + f + e + w[i] | 0;
			e = d; d = c; c = b << 30 | b >>> 2; b = a; a = t;
		}
		h[0] = h[0] + a | 0; h[1] = h[1] + b | 0; h[2] = h[2] + c | 0; h[3] = h[3] + d | 0; h[4] = h[4] + e | 0;
	}
	return hex(h);
}

function sha256(b) {
	const m = padded(b, false), w = new Int32Array(64), K = [], h = [];
	for (let n = 2; K.length < 64; n++) {
		let prime = true;
		for (let d = 2; d * d <= n; d++) if (n % d === 0) { prime = false; break }
		if (!prime) continue;
		const frac = (x) => (x - Math.floor(x)) * 4294967296 | 0;
		if (h.length < 8) h.push(frac(Math.sqrt(n)));
		K.push(frac(Math.cbrt(n)));
	}
	const rot = (x, n) => x >>> n | x << 32 - n;
	for (let o = 0; o < m.byteLength; o += 64) {
		for (let i = 0; i < 16; i++) w[i] = m.getInt32(o + i * 4);
		for (let i = 16; i < 64; i++) {
			const x = w[i - 15], y = w[i - 2];
			w[i] = w[i - 16] + (rot(x, 7) ^ rot(x, 18) ^ x >>> 3) + w[i - 7] + (rot(y, 17) ^ rot(y, 19) ^ y >>> 10);
		}
		let [a, b, c, d, e, f, g, q] = h;
		for (let i = 0; i < 64; i++) {
			const t1 = q + (rot(e, 6) ^ rot(e, 11) ^ rot(e, 25)) + (e & f ^ ~e & g) + K[i] + w[i] | 0;
			const t2 = (rot(a, 2) ^ rot(a, 13) ^ rot(a, 22)) + (a & b ^ a & c ^ b & c) | 0;
			q = g; g = f; f = e; e = d + t1 | 0; d = c; c = b; b = a; a = t1 + t2 | 0;
		}
		[a, b, c, d, e, f, g, q].forEach((x, i) => { h[i] = h[i] + x | 0 });
	}
	return hex(h);
}
