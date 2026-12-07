package nofakes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each snippet is a kind of fake hardware the scanner must catch, written
// to a temporary file (it's text here, not code in this package).
func TestScanCatchesFakes(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"regs_test.go":       "package x\ntype regs struct{}\nfunc (regs) Read32(off uint64) uint32 { return 0 }\nfunc (regs) Write32(off uint64, v uint32) {}\n",
		"disk_test.go":       "package x\ntype d struct{}\nfunc (d) BlockSize() int { return 512 }\nfunc (d) Blocks() uint64 { return 1 }\nfunc (d) ReadBlocks() error { return nil }\n",
		"named.go":           "package x\ntype FakeSSD struct{}\nfunc mockFirmware() {}\nvar dummyPHY int\n",
		"image_test.go":      "package x\nvar img = \"testdata/fat32.img.gz\"\n",
		"lib_test.go":        "package x\nimport _ \"go.uber.org/mock/gomock\"\n",
		"realcode.go":        "package x\ntype Window struct{}\nfunc (Window) Read32(off uint64) uint32 { return 0 }\nfunc (Window) Write32(off uint64, v uint32) {}\n",
		"plainlogic_test.go": "package x\nfunc TestAdd() {}\nfunc simple() {}\n",
	}
	var got []string
	for name, src := range cases {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(src), 0o644)
		for _, f := range scan(p) {
			got = append(got, name+" "+f.kind+" "+f.name)
		}
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{
		"regs_test.go stands in for mmio.Regs regs",
		"disk_test.go stands in for block.Device d",
		"named.go fake by name FakeSSD",
		"named.go fake by name mockFirmware",
		"named.go fake by name dummyPHY",
		"image_test.go disk image as a stand-in disk",
		"lib_test.go mocking library go.uber.org/mock/gomock",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missed %q; found:\n%s", want, all)
		}
	}
	for _, bad := range []string{"realcode.go", "plainlogic_test.go"} {
		if strings.Contains(all, bad) {
			t.Errorf("false positive in %s:\n%s", bad, all)
		}
	}
}
