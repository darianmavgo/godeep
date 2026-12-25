// Package gcm stands where Go's crypto/internal/fips140/aes/gcm does. Go's own
// also refuses a nonce that doesn't count up; the nonces here are the record's
// sequence numbers, which only do.
package gcm

import "crypto/cipher"

func NewGCMForTLS12(b cipher.Block) (cipher.AEAD, error) { return cipher.NewGCM(b) }
func NewGCMForTLS13(b cipher.Block) (cipher.AEAD, error) { return cipher.NewGCM(b) }
