package isp

import (
	"embed"
	"encoding/binary"
	"fmt"
	"io/fs"
	"strings"
)

// fw/ holds Apple's calibration setfiles when `make native` found them
// (fw/README.md); otherwise only the README.
//
//go:embed fw
var fwFS embed.FS

// setfileMagic is the first word (big-endian) of the setfile for each sensor
// version CH_INFO_GET reports, the ones Asahi supports (isp-cam.c).
var setfileMagic = map[uint32]uint32{
	0x248: 0x18200103, // isp_1820_01XX.dat
	0x364: 0x87200103, // isp_8720_01XX.dat
	0x558: 0x19210106, // isp_1921_01XX.dat: this Mac (M1 Pro)
}

// setfileFor finds the setfile for a sensor version in fsys by its first
// word. "" and no error: none for this sensor.
func setfileFor(fsys fs.FS, version uint32) (name string, b []byte, err error) {
	magic, ok := setfileMagic[version]
	if !ok {
		return "", nil, fmt.Errorf("no setfile is known for sensor %#x", version)
	}
	ents, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return "", nil, err
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".dat") {
			continue
		}
		b, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return "", nil, err
		}
		if len(b) >= 4 && binary.BigEndian.Uint32(b) == magic {
			return e.Name(), b, nil
		}
	}
	return "", nil, nil
}

// sensorInfo is what CH_INFO_GET's answer says of the sensor.
func sensorInfo(out []byte) (version uint32, serial string, ok bool) {
	if len(out) < infoSize {
		return 0, "", false
	}
	serial = strings.TrimRight(string(out[0x9e:0x9e+20]), "\x00 ")
	return binary.LittleEndian.Uint32(out[0x20:]), serial, true
}
