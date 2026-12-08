package agx

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"testing"

	"godeep/drivers/apple/agx/fw"
)

// The kernel VM addresses of the GPU's I/O mappings must be the ones
// Linux gave them on this Mac (its dmesg, whose InitData matched m1n1's
// calibration blobs): one block per mapping, elements back to back, a
// guard page after each block. MapMMIOArray advances the same way.
func TestIOMapAddressesMatchLinux(t *testing.T) {
	f, err := os.Open("../../../testdata/linuxref/20261202-215842-boot/dmesg.txt")
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	var want []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if _, rest, ok := strings.Cut(sc.Text(), "MMU: IO map: "); ok {
			want = append(want, rest)
		}
	}
	if len(want) == 0 {
		t.Fatal("no IO map lines in Linux's dmesg")
	}
	var got []string
	next := uint64(mmioLo)
	for _, m := range T6000.IOMaps {
		if m == nil {
			continue
		}
		dies := 1
		if m.PerDie {
			dies = T6000.NumDies
		}
		phys, size, _, err := planIOMap(m, dies)
		if err != nil {
			t.Fatal(err)
		}
		for i, p := range phys {
			got = append(got, fmt.Sprintf("%#x:%#x -> %#x", p, size, next+uint64(i)*size))
		}
		next += size*uint64(len(phys)) + PageSize
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("godeep:\n%s\nLinux:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestBlobDiffsNameFields(t *testing.T) {
	lay := fw.Layout{Size: 16, Fields: []fw.Field{{Name: "a", Off: 0, Size: 8}, {Name: "b", Off: 8, Size: 8}}}
	ours := make([]byte, 16)
	blob := []uint32{0, 7, 0, 9}
	ours[4] = 7
	got := blobDiffs(ours, blob, lay)
	if len(got) != 1 || got[0] != "0xc b+0x4: godeep 0x0, blob 0x9" {
		t.Fatalf("%q", got)
	}
}
