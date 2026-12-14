package sh

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
)

func TestHWBuiltin(t *testing.T) {
	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	ns.Mount("GODEEPDATA", memfs.New("GODEEPDATA"))

	run := func(args ...string) string {
		t.Helper()
		var buf bytes.Buffer
		env := Env{FS: ns, Out: &buf}
		if err := hwCmd(ctx, env, nil, args); err != nil {
			t.Fatalf("hw %v: %v", args, err)
		}
		return buf.String()
	}

	sum := run()
	for _, want := range []string{"CATEGORY", "security", "TOTAL"} {
		if !strings.Contains(sum, want) {
			t.Errorf("hw summary missing %q:\n%s", want, sum)
		}
	}

	sec := run("-security")
	for _, want := range []string{"Secure Enclave Processor (SEP)", "Touch ID Fingerprint Sensor (Mesa)", "Hardware AES Crypto Engine", "SecureROM"} {
		if !strings.Contains(sec, want) {
			t.Errorf("hw -security missing %q:\n%s", want, sec)
		}
	}

	syncOut := run("sync")
	if !strings.Contains(syncOut, "native Apple M1 Pro") {
		t.Errorf("unexpected hosted hw sync output: %q", syncOut)
	}
}
