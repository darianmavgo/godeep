package godev

import (
	"strings"
	"testing"
)

// diskutil apfs list, trimmed to the lines the finder reads. Macintosh HD
// and Omarchy are also System volumes; godeep's Data volume must not win.
const apfsList = `
+-- Container disk3 8A1C
|   APFS Container Reference:     disk3
|   +-> Volume disk3s1
|   |   APFS Volume Disk (Role):   disk3s1 (System)
|   |   Name:                      Macintosh HD (Case-insensitive)
|   |   Mount Point:               /
|   +-> Volume disk3s5
|       APFS Volume Disk (Role):   disk3s5 (Data)
|       Name:                      Macintosh HD - Data (Case-insensitive)
+-- Container disk2 AABB
|   APFS Container Reference:     disk2
|   +-> Volume disk2s1
|       APFS Volume Disk (Role):   disk2s1 (System)
|       Name:                      Omarchy (Case-insensitive)
+-- Container disk5 C0DE
    APFS Container Reference:     disk5
    +-> Volume disk5s2
    |   APFS Volume Disk (Role):   disk5s2 (Data)
    |   Name:                      godeep - Data (Case-insensitive)
    |   Mount Point:               Not Mounted
    +-> Volume disk5s1
        APFS Volume Disk (Role):   disk5s1 (System)
        Name:                      godeep (Case-insensitive)
        Mount Point:               Not Mounted
`

func TestGodeepSystemDisk(t *testing.T) {
	dev, err := godeepSystemDisk(apfsList)
	if err != nil || dev != "disk5s1" {
		t.Fatalf("got %q %v", dev, err)
	}
	if _, err := godeepSystemDisk("Name: godeep (Case-insensitive)\n"); err == nil {
		t.Fatal("a name with no System role was accepted")
	}
}

func TestBlessArgv(t *testing.T) {
	next := strings.Join(blessArgv(true, "/Volumes/godeep", true), " ")
	if next != "/usr/bin/arch -arm64 /usr/sbin/bless --mount /Volumes/godeep --setBoot --nextonly" {
		t.Fatalf("next: %s", next)
	}
	def := strings.Join(blessArgv(false, "/dev/disk5s1", false), " ")
	if def != "/usr/bin/arch -arm64 /usr/sbin/bless --device /dev/disk5s1 --setBoot" {
		t.Fatalf("default: %s", def)
	}
}

func TestInfoField(t *testing.T) {
	info := "   Volume Name:               godeep\n   Mount Point:               Not Mounted\n"
	if infoField(info, "Volume Name") != "godeep" || infoField(info, "Mount Point") != "Not Mounted" {
		t.Fatalf("parse: %q %q", infoField(info, "Volume Name"), infoField(info, "Mount Point"))
	}
	if strings.HasPrefix(infoField(info, "Mount Point"), "/") {
		t.Fatal("Not Mounted looked like a path")
	}
}
