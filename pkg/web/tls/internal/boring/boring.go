// Package boring stands where Go's crypto/internal/boring does, without BoringCrypto.
package boring

import (
	"crypto/cipher"
	"errors"
)

const Enabled = false

func Unreachable() {}

func NewGCMTLS(cipher.Block) (cipher.AEAD, error)   { return nil, errors.New("boring: not available") }
func NewGCMTLS13(cipher.Block) (cipher.AEAD, error) { return nil, errors.New("boring: not available") }
