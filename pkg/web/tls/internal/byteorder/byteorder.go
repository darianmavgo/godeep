// Package byteorder stands where Go's internal/byteorder does.
package byteorder

import "encoding/binary"

func LEUint32(b []byte) uint32                 { return binary.LittleEndian.Uint32(b) }
func BEAppendUint16(b []byte, v uint16) []byte { return binary.BigEndian.AppendUint16(b, v) }
