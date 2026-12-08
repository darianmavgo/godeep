package kernel

import (
	"strings"

	"testing"
)

func TestParseConf(t *testing.T) {
	c := ParseConf(strings.NewReader("# x\nnet = fd00::10/64\ndns=2606:4700:4700::1111\nrun = lsdev\nrun= ps\nbogus\nntp = off\nnet = nope\n"))
	if c.Net.Addr.String() != "fd00::10/64" || len(c.Net.DNS) != 1 || len(c.Run) != 2 || c.NTP != "off" || len(c.Errs) != 2 {
		t.Fatalf("%+v", c)
	}
}
