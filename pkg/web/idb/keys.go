package idb

import (
	"encoding/binary"
	"math"
	"strings"
)

// Keys as pkg/web/js/prelude/43_idb.js writes them: characters up to 0xff that sort as
// the keys do.

const (
	keyNumber = '\x10'
	keyDate   = '\x20'
	keyString = '\x30'
	keyArray  = '\x50'
)

func ofNumber(kind rune, n float64) string {
	if n == 0 {
		n = 0 // there is only one zero
	}
	bits := math.Float64bits(n)
	if math.Signbit(n) && n != 0 {
		bits = ^bits
	} else {
		bits = bits&^(1<<63) | 1<<63
	}
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], bits)
	var s strings.Builder
	s.WriteRune(kind)
	for _, c := range b {
		s.WriteRune(rune(c))
	}
	return s.String()
}

// NumberKey is the key that a number is.
func NumberKey(n float64) string { return ofNumber(keyNumber, n) }

// DateKey is the key that a Date is, by its milliseconds.
func DateKey(ms float64) string { return ofNumber(keyDate, ms) }

// StringKey is the key that a string is, by its UTF-16.
func StringKey(units []uint16) string {
	var s strings.Builder
	s.WriteRune(keyString)
	for _, u := range units {
		c := rune(u)
		if c < 0x7f {
			s.WriteRune(c + 1)
			continue
		}
		if c -= 0x7f; c < 0x4000 {
			s.WriteRune(0x80 | c>>8)
			s.WriteRune(c & 255)
			continue
		}
		c -= 0x4000
		s.WriteRune(0xc0 | c>>16)
		s.WriteRune(c >> 8 & 255)
		s.WriteRune(c & 255)
	}
	s.WriteByte(0)
	return s.String()
}

// ArrayKey is the key that an array of keys is.
func ArrayKey(keys []string) string { return string(keyArray) + strings.Join(keys, "") + "\x00" }
