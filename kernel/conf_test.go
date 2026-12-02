package kernel

import (
	"strings"

	"testing"
)

func TestParseConf(t *testing.T) {
	c := ParseConf(strings.NewReader("# x\nnet = 10.1.2.3/24\ndns=1.1.1.1\nrun = lsdev\nrun= ps\nbogus\nntp = off\nnet = nope\n"))
	if c.Net.Addr.String() != "10.1.2.3/24" || len(c.Net.DNS) != 1 || len(c.Run) != 2 || c.NTP != "off" || len(c.Errs) != 2 {
		t.Fatalf("%+v", c)
	}
}
