package sh

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/klog"
	"godeep/kernel/vfs"
)

func TestRTKitCmd(t *testing.T) {
	ctx := context.Background()
	log := klog.New(&bytes.Buffer{}, 0)
	log.Printf("smc: mbox +0s > ep 0x00 0x0060000000000220")
	log.Printf("nvme0: mbox +0s < ep 0x00 0x00100000000c000b")
	log.Printf("something else")
	ns := vfs.New(ctx, nil)
	ns.Mount("ram", memfs.New("ram"))
	var out bytes.Buffer
	env := Env{Log: log, FS: ns, Out: &out}
	if err := rtkitCmd(ctx, env, nil, []string{"smc"}); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "smc: mbox") || strings.Contains(s, "nvme0") {
		t.Fatalf("rtkit smc: %q", s)
	}
	out.Reset()
	if err := rtkitCmd(ctx, env, nil, []string{"-o", "ram:/t.trace"}); err != nil {
		t.Fatal(err)
	}
	vol, _ := ns.Open(ctx, "ram")
	f, err := vol.Open("t.trace")
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4096)
	n, _ := f.Read(buf)
	if got := string(buf[:n]); strings.Count(got, "mbox") != 2 {
		t.Fatalf("saved: %q", got)
	}
	if err := rtkitCmd(ctx, Env{Log: klog.New(&bytes.Buffer{}, 0), Out: &out}, nil, nil); err == nil || !strings.Contains(err.Error(), "godeep.rtkittrace") {
		t.Fatalf("no trace: %v", err)
	}
}
