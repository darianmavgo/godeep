package bluetooth

import (
	"encoding/hex"
	"testing"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func b16(t *testing.T, s string) (r [16]byte) { copy(r[:], unhex(t, s)); return }
func b7(t *testing.T, s string) (r [7]byte)   { copy(r[:], unhex(t, s)); return }

// RFC 4493 §4 examples.
func TestAESCMAC(t *testing.T) {
	key := unhex(t, "2b7e151628aed2a6abf7158809cf4f3c")
	for _, tc := range []struct{ msg, mac string }{
		{"", "bb1d6929e95937287fa37d129b756746"},
		{"6bc1bee22e409f96e93d7e117393172a", "070a16b46b4d4144f79bdd9dd04a287c"},
		{"6bc1bee22e409f96e93d7e117393172aae2d8a571e03ac9c9eb76fac45af8e5130c81c46a35ce411",
			"dfa66747de9ae63030ca32611497c827"},
		{"6bc1bee22e409f96e93d7e117393172aae2d8a571e03ac9c9eb76fac45af8e5130c81c46a35ce411e5fbc1191a0a52eff69f2445df4f9b17ad2b417be66c3710",
			"51f0bebf7e3b9d92fc49741779363cfe"},
	} {
		got := aesCMAC(key, unhex(t, tc.msg))
		if hex.EncodeToString(got[:]) != tc.mac {
			t.Errorf("CMAC(%d bytes) = %x, want %s", len(tc.msg)/2, got, tc.mac)
		}
	}
}

// The Core specification's SMP sample data, in SMP byte order (as in
// Linux's net/bluetooth/smp.c self-test).
const (
	vecU = "e69d350e480103ccdbfdf4ac1191f4efb9a5f9e9a7832c5e2cbe97f2d203b020"
	vecV = "fdc57ff449dd4f6bfb7c9df1c29acb592ae7d4eefbfc0a909abbf6323d8b1855"
	vecX = "abae2b71ecb2ffff3e7377d15484cbd5"
)

func TestF4(t *testing.T) {
	got := f4(unhex(t, vecU), unhex(t, vecV), b16(t, vecX), 0)
	if want := "2d8774a9bea1edf11cbda907f116c9f2"; hex.EncodeToString(got[:]) != want {
		t.Fatalf("f4 = %x, want %s", got, want)
	}
}

func TestF5(t *testing.T) {
	w := unhex(t, "98a6bf73f3348d86f166f8b4136b79999b7d390aa610103405adc857a33402ec")
	mackey, ltk := f5(w, b16(t, vecX), b16(t, "cfc43dfff78365216e5fa725cce7e8a6"),
		b7(t, "cebf3737125600"), b7(t, "c1cf2d7013a700"))
	if want := "206e63ce206a3ffd024a08a176f16529"; hex.EncodeToString(mackey[:]) != want {
		t.Errorf("f5 mackey = %x, want %s", mackey, want)
	}
	if want := "380a7594b522059823cdd76911798669"; hex.EncodeToString(ltk[:]) != want {
		t.Errorf("f5 ltk = %x, want %s", ltk, want)
	}
}

func TestF6(t *testing.T) {
	got := f6(b16(t, "206e63ce206a3ffd024a08a176f16529"), b16(t, vecX), b16(t, "cfc43dfff78365216e5fa725cce7e8a6"),
		b16(t, "c80f2d0cd242da0854bb53b43b34a312"), [3]byte{0x02, 0x01, 0x01},
		b7(t, "cebf3737125600"), b7(t, "c1cf2d7013a700"))
	if want := "618f95da090b6cd2c5e8d09c9873c4e3"; hex.EncodeToString(got[:]) != want {
		t.Fatalf("f6 = %x, want %s", got, want)
	}
}

// Legacy c1 and s1: the Core specification's examples (Vol 3, Part H,
// §2.2.3 and §2.2.4), written most significant byte first there and
// reversed here into SMP order.
func TestC1S1(t *testing.T) {
	var k [16]byte // TK 0
	r := revb16(t, "5783d52156ad6f0e6388274ec6702ee0")
	preq := [7]byte{0x01, 0x01, 0x00, 0x00, 0x10, 0x07, 0x07}
	pres := [7]byte{0x02, 0x03, 0x00, 0x00, 0x08, 0x00, 0x05}
	ia := rev6(t, "a1a2a3a4a5a6")
	ra := rev6(t, "b1b2b3b4b5b6")
	got := c1(k, r, preq, pres, 1, 0, ia, ra)
	if want := revhex(t, "1e1e3fef878988ead2a74dc5bef13b86"); hex.EncodeToString(got[:]) != want {
		t.Errorf("c1 = %x, want %s", got, want)
	}
	stk := s1(k, revb16(t, "000f0e0d0c0b0a091122334455667788"), revb16(t, "010203040506070899aabbccddeeff00"))
	if want := revhex(t, "9a1fe1f0e8b0f49b5b4216ae796da062"); hex.EncodeToString(stk[:]) != want {
		t.Errorf("s1 = %x, want %s", stk, want)
	}
}

func revhex(t *testing.T, s string) string { return hex.EncodeToString(reversed(unhex(t, s))) }
func revb16(t *testing.T, s string) (r [16]byte) {
	copy(r[:], reversed(unhex(t, s)))
	return
}
func rev6(t *testing.T, s string) (r [6]byte) {
	copy(r[:], reversed(unhex(t, s)))
	return
}

// Linux's net/bluetooth/smp.c self-test values (the Core spec's sample data).
func TestG2(t *testing.T) {
	got := g2(unhex(t, vecU), unhex(t, vecV), b16(t, vecX), b16(t, "cfc43dfff78365216e5fa725cce7e8a6"))
	if want := uint32(0x2f9ed5ba % 1000000); got != want {
		t.Fatalf("g2 = %d, want %d", got, want)
	}
}

func TestAH(t *testing.T) {
	got := ah(b16(t, "9b7d390aa610103405adc857a33402ec"), [3]byte{0x94, 0x81, 0x70})
	if want := [3]byte{0xaa, 0xfb, 0x0d}; got != want {
		t.Fatalf("ah = %x, want %x", got, want)
	}
}

func TestPairingMethod(t *testing.T) {
	const (
		do, dyn, ko, nio, kd = smpIODisplayOnly, smpIODisplayYesNo, smpIOKeyboardOnly, smpIONoInputNoOutput, smpIOKeyboardDisplay
	)
	for _, tc := range []struct {
		ini, rsp byte
		sc, mitm bool
		want     method
	}{
		{kd, ko, true, true, passkeyShow},  // a keyboard: we show, it types
		{kd, ko, false, true, passkeyShow}, // the same, legacy
		{kd, ko, true, false, justWorks},   // nobody asked for MITM protection
		{kd, nio, true, true, justWorks},   // a mouse
		{kd, dyn, true, true, numericCmp},  // a phone
		{kd, dyn, false, true, passkeyType},
		{kd, kd, true, true, numericCmp},
		{kd, kd, false, true, passkeyShow},
		{kd, do, true, true, passkeyType}, // it shows, we type
		{nio, ko, true, true, justWorks},
		{ko, ko, true, true, passkeyBoth},
		{dyn, dyn, false, true, justWorks},
	} {
		if got := pairingMethod(tc.ini, tc.rsp, tc.sc, tc.mitm); got != tc.want {
			t.Errorf("pairingMethod(ini %d, rsp %d, sc %v, mitm %v) = %v (%d), want %d", tc.ini, tc.rsp, tc.sc, tc.mitm, got, got, tc.want)
		}
	}
}

func TestResolves(t *testing.T) {
	irk := b16(t, "9b7d390aa610103405adc857a33402ec")
	a := Addr{B: [6]byte{0xaa, 0xfb, 0x0d, 0x94, 0x81, 0x70}, Random: true}
	if !resolves(irk, a) {
		t.Fatal("the spec's address doesn't resolve")
	}
	a.B[0] ^= 1
	if resolves(irk, a) {
		t.Fatal("a changed hash still resolves")
	}
}
