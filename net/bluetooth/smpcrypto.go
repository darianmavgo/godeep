package bluetooth

import (
	"crypto/aes"
	"crypto/subtle"
	"encoding/binary"
)

// SMP's cryptographic functions (Core 5.3, Vol 3, Part H, §2.2). Every
// argument and result here is least significant byte first, as SMP sends
// them; the functions reverse to the spec's most-significant-first order
// around AES (as Linux's net/bluetooth/smp.c does).

func reversed(b []byte) []byte {
	r := make([]byte, len(b))
	for i := range b {
		r[len(b)-1-i] = b[i]
	}
	return r
}

// aesCMAC is AES-CMAC (RFC 4493) in the spec's byte order: key and message
// most significant first.
func aesCMAC(key, msg []byte) [16]byte {
	c, err := aes.NewCipher(key)
	if err != nil {
		panic(err) // key is always 16 bytes
	}
	var l, k1, k2 [16]byte
	c.Encrypt(l[:], l[:])
	shift := func(dst, src *[16]byte) {
		var carry byte
		for i := 15; i >= 0; i-- {
			dst[i] = src[i]<<1 | carry
			carry = src[i] >> 7
		}
		if src[0]&0x80 != 0 {
			dst[15] ^= 0x87
		}
	}
	shift(&k1, &l)
	shift(&k2, &k1)
	n := (len(msg) + 15) / 16
	complete := n > 0 && len(msg)%16 == 0
	if n == 0 {
		n = 1
	}
	var last [16]byte
	if complete {
		copy(last[:], msg[(n-1)*16:])
		subtle.XORBytes(last[:], last[:], k1[:])
	} else {
		rest := msg[(n-1)*16:]
		copy(last[:], rest)
		last[len(rest)] = 0x80
		subtle.XORBytes(last[:], last[:], k2[:])
	}
	var x [16]byte
	for i := 0; i < n-1; i++ {
		subtle.XORBytes(x[:], x[:], msg[i*16:(i+1)*16])
		c.Encrypt(x[:], x[:])
	}
	subtle.XORBytes(x[:], x[:], last[:])
	c.Encrypt(x[:], x[:])
	return x
}

// smpCMAC is AES-CMAC on SMP-ordered key and message, with an SMP-ordered
// result.
func smpCMAC(key, msg []byte) [16]byte {
	m := aesCMAC(reversed(key), reversed(msg))
	var out [16]byte
	copy(out[:], reversed(m[:]))
	return out
}

// f4 is the LE Secure Connections confirm value function.
func f4(u, v []byte, x [16]byte, z byte) [16]byte {
	m := make([]byte, 0, 65)
	m = append(m, z)
	m = append(m, v...)
	m = append(m, u...)
	return smpCMAC(x[:], m)
}

// f5 derives the MacKey and the LTK from the DHKey w.
func f5(w []byte, n1, n2 [16]byte, a1, a2 [7]byte) (mackey, ltk [16]byte) {
	salt := []byte{0xbe, 0x83, 0x60, 0x5a, 0xdb, 0x0b, 0x37, 0x60, 0x38, 0xa5, 0xf5, 0xaa, 0x91, 0x83, 0x88, 0x6c}
	t := smpCMAC(salt, w)
	m := make([]byte, 0, 53)
	m = append(m, 0x00, 0x01) // length 256
	m = append(m, a2[:]...)
	m = append(m, a1[:]...)
	m = append(m, n2[:]...)
	m = append(m, n1[:]...)
	m = append(m, 0x65, 0x6c, 0x74, 0x62) // "btle"
	m = append(m, 0)                      // counter
	mackey = smpCMAC(t[:], m)
	m[52] = 1
	ltk = smpCMAC(t[:], m)
	return
}

// f6 is the DHKey check function.
func f6(w, n1, n2, r [16]byte, iocap [3]byte, a1, a2 [7]byte) [16]byte {
	m := make([]byte, 0, 65)
	m = append(m, a2[:]...)
	m = append(m, a1[:]...)
	m = append(m, iocap[:]...)
	m = append(m, r[:]...)
	m = append(m, n2[:]...)
	m = append(m, n1[:]...)
	return smpCMAC(w[:], m)
}

// e is the legacy security function: AES-128 in the spec's byte order.
func smpE(k, plain [16]byte) [16]byte {
	c, err := aes.NewCipher(reversed(k[:]))
	if err != nil {
		panic(err)
	}
	var out [16]byte
	c.Encrypt(out[:], reversed(plain[:]))
	copy(out[:], reversed(out[:]))
	return out
}

// c1 is legacy pairing's confirm value function. preq and pres are the
// Pairing Request and Response PDUs (7 bytes, opcode first); iat/rat the
// initiator's and responder's address types.
func c1(k, r [16]byte, preq, pres [7]byte, iat, rat byte, ia, ra [6]byte) [16]byte {
	var p1 [16]byte
	p1[0], p1[1] = iat, rat
	copy(p1[2:], preq[:])
	copy(p1[9:], pres[:])
	var x [16]byte
	subtle.XORBytes(x[:], r[:], p1[:])
	x = smpE(k, x)
	var p2 [16]byte
	copy(p2[:], ra[:])
	copy(p2[6:], ia[:])
	subtle.XORBytes(x[:], x[:], p2[:])
	return smpE(k, x)
}

// s1 is legacy pairing's key generation function (the STK).
func s1(k, r1, r2 [16]byte) [16]byte {
	var r [16]byte
	copy(r[:8], r2[:8])
	copy(r[8:], r1[:8])
	return smpE(k, r)
}

// g2 is LE Secure Connections' numeric comparison value: the six digits
// both sides show.
func g2(u, v []byte, x, y [16]byte) uint32 {
	m := make([]byte, 0, 80)
	m = append(m, y[:]...)
	m = append(m, v...)
	m = append(m, u...)
	out := smpCMAC(x[:], m)
	return binary.LittleEndian.Uint32(out[:]) % 1000000
}

// ah is the random address hash: a resolvable private address prand||hash
// belongs to the device whose IRK gives ah(irk, prand) == hash.
func ah(irk [16]byte, prand [3]byte) [3]byte {
	var r [16]byte
	copy(r[:], prand[:])
	e := smpE(irk, r)
	return [3]byte{e[0], e[1], e[2]}
}
