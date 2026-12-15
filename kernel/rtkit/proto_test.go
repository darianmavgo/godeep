package rtkit

import "testing"

// Linux's answer to the AOP on this Mac: testdata/linuxref/
// 20261202-215842-boot/rtkit/aop.boot.trace, a 64 KB buffer at 0xfffe0000.
func TestOSLogReply(t *testing.T) {
	if got := oslogReply(0x10000, 0xfffe0000); got != 0x01100000000fffe0 {
		t.Errorf("oslogReply = %#016x", got)
	}
}
