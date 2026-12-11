//go:build godeep && arm64 && goboot

package goboot

import (
	"crypto/aes"
	"crypto/sha256"
	"encoding/binary"
	"sync"
	_ "unsafe"
)

// The Go runtime needs a random source (map seeds, crypto/rand). Same
// AES-CTR fast-key-erasure DRBG as board/applem1. The first seed is the
// boot-time counter, which is NOT secure entropy; cmd/goboot mixes in the
// ADT's /chosen/random-seed (iBoot's) with MixSeed before anything needs
// keys. kboot (phase 5) passes fresh seeds to the kernel, as m1n1 does.
var drbg struct {
	sync.Mutex
	seed [32]byte
}

//go:linkname initRNG runtime/godeep.InitRNG
func initRNG() {
	c := CPU.Counter()
	for i := 0; i < 4; i++ {
		binary.LittleEndian.PutUint64(drbg.seed[i*8:], c*0x9e3779b97f4a7c15+uint64(i))
	}
}

//go:linkname getRandomData runtime/godeep.GetRandomData
func getRandomData(b []byte) {
	var counter uint64
	var block [aes.BlockSize]byte
	inc := func() {
		counter++
		binary.LittleEndian.PutUint64(block[:], counter)
	}

	drbg.Lock()
	c, err := aes.NewCipher(drbg.seed[:])
	if err != nil {
		panic(err)
	}
	// key erasure: derive the next seed before producing output
	c.Encrypt(drbg.seed[:aes.BlockSize], block[:])
	inc()
	c.Encrypt(drbg.seed[aes.BlockSize:], block[:])
	inc()
	drbg.Unlock()

	for len(b) >= aes.BlockSize {
		c.Encrypt(b[:aes.BlockSize], block[:])
		inc()
		b = b[aes.BlockSize:]
	}
	if len(b) > 0 {
		c.Encrypt(block[:], block[:])
		copy(b, block[:])
	}
}

// MixSeed folds entropy into the DRBG: seed = SHA-256(seed || b).
func MixSeed(b []byte) {
	drbg.Lock()
	h := sha256.New()
	h.Write(drbg.seed[:])
	h.Write(b)
	copy(drbg.seed[:], h.Sum(nil))
	drbg.Unlock()
}
