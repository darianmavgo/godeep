package wire

import (
	"strings"
	"testing"
)

// TestHead has the head of an answer come in pieces of every size.
func TestHead(t *testing.T) {
	const head = "HTTP/1.1 200 OK\r\nx-b:  two \r\nX-A: one\r\n\r\n"
	for _, c := range []struct{ come, want string }{
		{head + "body\r\n\r\nmore", head},
		{"HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 103 Early Hints\r\nA: b\r\n\r\n" + head, head},
		{"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n\r\n\x81\x00", "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n\r\n"},
		{"HTTP/1.1 200 OK\r\n\r\n", "HTTP/1.1 200 OK\r\n\r\n"},
		{"HTTP/1.1 200 OK\r\nA: b\r\n", ""},
		{"HTTP/1.1 200 OK\r\nA: " + strings.Repeat("b", maxHead+10) + "\r\n\r\n", ""},
	} {
		for _, size := range []int{1, 2, 3, 5, 17, 4096, len(c.come)} {
			g := &Got{}
			for rest := c.come; rest != ""; {
				n := min(size, len(rest))
				g.take([]byte(rest[:n]))
				rest = rest[n:]
			}
			if got := g.Head(); got != c.want {
				t.Fatalf("%.60q in pieces of %d: %.80q", c.come, size, got)
			}
		}
	}
}
