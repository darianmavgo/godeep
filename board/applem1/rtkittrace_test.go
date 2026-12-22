package applem1

import (
	"testing"

	"godeep/drivers/apple/ans"
	"godeep/drivers/apple/aop"
	"godeep/drivers/apple/dcp"
	"godeep/drivers/apple/smc"
)

func TestRTKitTrace(t *testing.T) {
	if c := rtkitTrace(smc.Config{Mailbox: 1}).(smc.Config); !c.Trace || c.Mailbox != 1 {
		t.Fatalf("smc: %+v", c)
	}
	if c := rtkitTrace(ans.Config{}).(ans.Config); !c.Trace {
		t.Fatal("ans")
	}
	if c := rtkitTrace(aop.Config{}).(aop.Config); !c.Trace {
		t.Fatal("aop")
	}
	if c := rtkitTrace(dcp.FDTConfig{}).(dcp.FDTConfig); !c.Trace {
		t.Fatal("dcp")
	}
	if c := rtkitTrace(42); c != 42 {
		t.Fatal("non-RTKit config changed")
	}
}
