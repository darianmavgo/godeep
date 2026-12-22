package isp

import (
	"encoding/binary"
	"testing"
	"testing/fstest"
)

func TestSetfileFor(t *testing.T) {
	file := func(magic uint32) *fstest.MapFile {
		b := make([]byte, 64)
		binary.BigEndian.PutUint32(b, magic)
		return &fstest.MapFile{Data: b}
	}
	dir := fstest.MapFS{
		"isp_1922_02XX.dat": file(0x19220201),
		"isp_1921_01XX.dat": file(0x19210106),
		"README.md":         &fstest.MapFile{Data: []byte("x")},
	}
	if name, b, err := setfileFor(dir, 0x558); err != nil || name != "isp_1921_01XX.dat" || len(b) != 64 {
		t.Errorf("0x558: %q %d %v", name, len(b), err)
	}
	if name, b, err := setfileFor(dir, 0x248); err != nil || name != "" || b != nil {
		t.Errorf("0x248 without its file: %q %v", name, err)
	}
	if _, _, err := setfileFor(dir, 0x999); err == nil {
		t.Error("an unknown sensor has a setfile")
	}
}

func TestSensorInfo(t *testing.T) {
	out := cmdInfo(0)
	binary.LittleEndian.PutUint32(out[0x20:], 0x558)
	copy(out[0x9e:], "FC0123456789")
	if v, sn, ok := sensorInfo(out); !ok || v != 0x558 || sn != "FC0123456789" {
		t.Errorf("%#x %q %v", v, sn, ok)
	}
	if len(cmdSetFile(0, 1<<40, 0xad40)) != 0x18 {
		t.Error("set file is 0x18 bytes")
	}
}
