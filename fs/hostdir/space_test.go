//go:build windows || darwin || linux

package hostdir

import "testing"

func TestSpace(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if total, free, err := d.Space(); err != nil || free <= 0 || total < free {
		t.Errorf("%d bytes, %d of them free: %v", total, free, err)
	}
}
