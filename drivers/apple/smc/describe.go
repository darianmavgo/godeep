package smc

import (
	"fmt"
	"math/bits"

	"godeep/kernel/rtkit"
)

// msgKeyByIndex asks for the name of the key at an index (Linux macsmc's
// SMC_MSG_GET_KEY_BY_INDEX); godeep doesn't send it, Linux's probe does.
const msgKeyByIndex = 0x12

// NewDescriber returns an rtkit.AppDescriber for the SMC's endpoint
// (0x20), for traces and rtkitdiff. A command is
// msg(7:0) id(15:12) size(23:16) wsize(31:24) arg(63:32), where arg is a
// key's four characters or an index; a reply is result(7:0) id(15:12)
// size(31:16) data(63:32), except the reply to INIT, which is the shared
// buffer's address. That's why it keeps state: it remembers each id's
// command, so it knows an INIT's reply, and that a key-by-index reply
// holds the key byte-swapped (Linux macsmc swab32s it).
func NewDescriber() rtkit.AppDescriber {
	initPending := false
	pending := map[uint64]uint64{} // id -> command
	return func(e rtkit.TraceEvent) string {
		if e.EP != Endpoint {
			return ""
		}
		v := e.Data
		if e.Out {
			msg, id, size, wsize, arg := v&0xff, v>>12&0xf, v>>16&0xff, v>>24&0xff, uint32(v>>32)
			pending[id] = msg
			switch msg {
			case msgInit:
				initPending = true
				return "INIT"
			case msgReadKey:
				return fmt.Sprintf("read key %s, %d bytes (id %d)", quoteKey(arg), size, id)
			case msgWriteKey:
				return fmt.Sprintf("write key %s, %d bytes (id %d)", quoteKey(arg), size, id)
			case msgRWKey:
				return fmt.Sprintf("write+read key %s, %d in, %d out (id %d)", quoteKey(arg), wsize, size, id)
			case msgKeyInfo:
				return fmt.Sprintf("key info %s (id %d)", quoteKey(arg), id)
			case msgKeyByIndex:
				return fmt.Sprintf("key at index %d (id %d)", arg, id)
			}
			return fmt.Sprintf("command %#x (id %d)", msg, id)
		}
		if initPending {
			initPending = false
			return fmt.Sprintf("INIT reply: shared buffer at %#x", v)
		}
		if v&0xff == msgNotify {
			return fmt.Sprintf("notification %#08x", uint32(v>>32))
		}
		res, id, size, data := v&0xff, v>>12&0xf, v>>16&0xffff, uint32(v>>32)
		cmd, known := pending[id]
		delete(pending, id)
		s := fmt.Sprintf("reply (id %d) result %#x, %d bytes", id, res, size)
		if res != 0 {
			return s + " (error)"
		}
		if known && cmd == msgKeyByIndex {
			return fmt.Sprintf("reply (id %d): key %s", id, quoteKey(bits.ReverseBytes32(data)))
		}
		if printableKey(data) {
			return s + ", " + quoteKey(data)
		}
		if size > 0 && size <= 4 { // the value's bytes, in data's low bytes first
			s += ", bytes"
			for i := uint64(0); i < size; i++ {
				s += fmt.Sprintf(" %02x", byte(data>>(8*i)))
			}
		}
		return s
	}
}

func printableKey(k uint32) bool {
	for i := 0; i < 4; i++ {
		c := byte(k >> (24 - 8*i))
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

func quoteKey(k uint32) string {
	if printableKey(k) {
		return "'" + keyName(k) + "'"
	}
	return fmt.Sprintf("%#08x", k)
}
