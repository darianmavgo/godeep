package webm

import (
	"encoding/binary"
	"errors"

	"godeep/pkg/mp4"
)

// Encrypted WebM, as Chromium's media/formats/webm/webm_crypto_helpers.cc and
// webm_content_encodings_client.cc read it.

const (
	idContentEncodings uint32 = 0x6D80
	idContentEncoding  uint32 = 0x6240
	idEncodingOrder    uint32 = 0x5031
	idEncodingScope    uint32 = 0x5032
	idEncodingType     uint32 = 0x5033
	idEncryption       uint32 = 0x5035
	idEncAlgo          uint32 = 0x47E1
	idEncKeyID         uint32 = 0x47E2
	idEncAESSettings   uint32 = 0x47E7
	idAESCipherMode    uint32 = 0x47E8
)

// keyOf reads a track's content encodings: its frames are encrypted with the
// key of the first one's id. An error is that they are something else, too.
func keyOf(b []byte) (key []byte, err error) {
	number := func(b []byte, least, most uint64) error {
		if v, err := readUint(b); err != nil {
			return err
		} else if v < least || v > most {
			return errors.New("webm: an encoding of the frames that isn't known")
		}
		return nil
	}
	count := uint64(0)
	err = eachChild(b, func(id uint32, body []byte) error {
		if id != idContentEncoding {
			return nil
		}
		kind, sealed := false, false
		err := eachChild(body, func(id uint32, body []byte) error {
			switch id {
			case idEncodingOrder:
				return number(body, count, count)
			case idEncodingScope: // of the frames, their codec's data or both
				return number(body, 1, 3)
			case idEncodingType: // the other one is compression
				kind = true
				return number(body, 1, 1)
			case idEncryption:
				sealed = true
				return eachChild(body, func(id uint32, body []byte) error {
					switch id {
					case idEncAlgo:
						return number(body, 0, 5)
					case idEncKeyID:
						if len(body) == 0 {
							return errors.New("webm: a key's id is empty")
						}
						if count == 0 {
							key = append([]byte(nil), body...)
						}
					case idEncAESSettings:
						return eachChild(body, func(id uint32, body []byte) error {
							if id == idAESCipherMode {
								return number(body, 1, 1) // CTR
							}
							return nil
						})
					}
					return nil
				})
			}
			return nil
		})
		if count++; err == nil && !(kind && sealed) {
			err = errors.New("webm: compressed frames aren't supported")
		}
		return err
	})
	if err == nil && count == 0 {
		err = errors.New("webm: encodings of the frames, and none is there")
	}
	return key, err
}

var errSealed = errors.New("webm: an encrypted block is damaged")

// unseal reads what is before the data of a frame of size bytes, of a track
// whose frames are encrypted: how this one is, if it is, and how many bytes
// that takes. b is the frame's beginning.
func unseal(key, b []byte, size int) (c *mp4.Crypt, n int, err error) {
	if len(b) < 1 || size < 1 {
		return nil, 0, errSealed
	}
	flags := b[0]
	if flags&1 == 0 {
		return nil, 1, nil
	}
	if len(b) < 9 || size < 9 {
		return nil, 0, errSealed
	}
	c = &mp4.Crypt{Scheme: "cenc", Key: key}
	copy(c.IV[:8], b[1:9])
	if n = 9; flags&2 == 0 {
		return c, n, nil
	}
	if len(b) < 10 {
		return nil, 0, errSealed
	}
	// Where the parts begin that are encrypted, and those that aren't.
	count := int(b[9])
	if n = 10 + 4*count; len(b) < n || size <= n {
		return nil, 0, errSealed
	}
	size -= n
	last, clear := 0, 0
	for i := 0; i <= count; i++ {
		to := size
		if i < count {
			if at := binary.BigEndian.Uint32(b[10+4*i:]); uint64(at) <= uint64(size) {
				to = int(at)
			} else {
				return nil, 0, errSealed
			}
		}
		if to < last {
			return nil, 0, errSealed
		}
		part := mp4.Part{Clear: to - last}
		if i%2 == 1 {
			part = mp4.Part{Clear: clear, Sealed: to - last}
		} else if clear = to - last; i < count {
			last = to
			continue
		}
		if part == (mp4.Part{}) {
			return nil, 0, errSealed
		}
		c.Parts = append(c.Parts, part)
		last = to
	}
	return c, n, nil
}
