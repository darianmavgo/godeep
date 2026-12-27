package ave

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"godeep/kernel/dma"
)

// commandSums are SHA-256 sums of the commands Linux's driver
// (omacom/linux-aurora, ave-writer.c, compiled as a program) builds for the
// same videos with the buffers at the same addresses. First Start, then one
// Process for each picture.
var commandSums = []struct {
	dir  string
	in   Params
	sums []string
}{
	{"c1", Params{Width: 640, Height: 480, FPSNum: 30, FPSDen: 1, GOP: 4, Quality: 50, Profile: Main}, []string{
		"d1b0cfc82b1ebdb7b02356e9bc08198b8091b198f51abb18224f40e8820a06ec",
		"efba9fd9f45884aade5c005b175228d37b07fc170995b100e67f9b27beb49f79",
		"1364abc29fcfe67d1845aa1d05b11935649eba57880cae6c88dc2c40c7ee76ba",
		"1d036aecb7c14ff4cbe38bd815c0f8777e4389e8a9594a8dc31db2e1082936a2",
		"299cac4840d55f9031e6ba5a678572d169a4453addaea7f5166cfbbd3d786478",
		"8b811aea1e1be51966a33e9b0d8c91421bf5b9a3ccea18410aa7a97d90db08e0",
		"46cf9a80ede1c7ee3cb85ad5d3c34b49a8786e7bb020cd8af66c53de6fe311db",
	}},
	{"c2", Params{Width: 1920, Height: 1080, FPSNum: 60, FPSDen: 1, GOP: 30, Quality: 70, Profile: High}, []string{
		"e83f8aced9ae4437ac143d614b4e309839e99970323ffbc923f2e1ce4b7090d9",
		"9801ceae86e8ed170b0ca66732af423ac80fe7c82d2cab33813e41275038122b",
		"49592df6abfb902b34fd5143000c8fa44475ded00f09f6b33bbccecde94be7f2",
		"fd2959b6147ff154dc3cacc2370d9e183367d3ff16b474980ca9a4d51b20f4ec",
	}},
	{"c3", Params{Width: 704, Height: 496, FPSNum: 30000, FPSDen: 1001, GOP: 2, Quality: 90, Profile: Baseline}, []string{
		"9a372728f1964a23c707193963f065ef856b4e584e86a53983b029bd010bed7a",
		"787ed4a8c378bf454a7e5f1e026aec902f91d3842d0f8566bdd51a8abe252557",
		"623664082ba39333c9b57ed3311b78fef4606501aab9b46f2158674520a50c8f",
		"10470b666e768551638be9e27df67e5da0b696e0fe2d98def9aaf5340a588876",
		"c26e3f623e701b11dd66b30062f9c18afec0f421d7d3ac8872dd27940533786c",
	}},
	{"c4", Params{Width: 320, Height: 240, FPSNum: 25, FPSDen: 1, GOP: 1, Quality: 30, Profile: Main}, []string{
		"7fe3de8ceaf59b4028bc216ffa34cc7f2d01c3b57fdd185ba3605b92883f2961",
		"304fbf37366e44382aa3b0e804e5ea6cfa5720cd62993706768f375445cb5021",
		"ead1389d2c383b2f7d5c642b355109615831c7b8dd2d4a97f2acca53174c638a",
		"10f68a9a70fc2887d2036a9db3fd9f3aae0b541db6c7e8e8fc35c22bc36ec7c5",
	}},
}

// TestCommandsMatchLinux builds the same commands. With AVE_REF set to the
// folder of the files behind the sums it names the first byte that differs.
func TestCommandsMatchLinux(t *testing.T) {
	for _, v := range commandSums {
		p, err := v.in.resolve()
		if err != nil {
			t.Fatal(err)
		}
		a := dma.New(dma.Region{Base: 0x100_0000_0000, Mem: make([]byte, 192<<20)}).Translated(iovaBase)
		b, err := p.allocate(a)
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range v.sums {
			name, c := "start", make(command, startSize)
			token := uint64(tokenBase + (i+2)*tokenStep) // Open had the first
			if i == 0 {
				p.start(c, b, 10, token)
			} else {
				name, c = "process"+string(rune('0'+i-1)), make(command, processSize)
				p.process(c, b, 10, token, uint32(i-1), p.qp)
			}
			got := sha256.Sum256(c)
			if hex.EncodeToString(got[:]) == want {
				continue
			}
			t.Errorf("%s %s differs from Linux's", v.dir, name)
			ref, err := os.ReadFile(filepath.Join(os.Getenv("AVE_REF"), v.dir, name))
			if err != nil {
				continue
			}
			for o, n := 0, 0; o < len(ref) && n < 12; o += 4 {
				if string(ref[o:o+4]) != string(c[o:o+4]) {
					t.Errorf("  %#x: Linux % x, here % x", o, ref[o:o+4], []byte(c[o:o+4]))
					n++
				}
			}
		}
	}
}

func TestH264FirmwareRateControlAndForceKey(t *testing.T) {
	in := Params{Width: 1920, Height: 1080, FPSNum: 30, FPSDen: 1, GOP: 30, Quality: 60, Profile: High, BitRate: 8_000_000, MinQP: 12, MaxQP: 46}
	p, err := in.resolve()
	if err != nil {
		t.Fatal(err)
	}
	a := dma.New(dma.Region{Base: 0x100_0000_0000, Mem: make([]byte, 192<<20)}).Translated(iovaBase)
	b, err := p.allocate(a)
	if err != nil {
		t.Fatal(err)
	}
	st := make(command, startSize)
	p.start(st, b, 10, 400)
	le := binary.LittleEndian
	if got := le.Uint32(st[0xff50:]); got != 1 {
		t.Fatalf("rc_mode = %d, want 1", got)
	}
	if got := le.Uint32(st[0xff30:]); got != 8_000_000 {
		t.Fatalf("bitrate = %d, want 8000000", got)
	}
	if le.Uint32(st[0xff88:]) != 12 || le.Uint32(st[0xff8c:]) != 46 || le.Uint32(st[0x105a8:]) != 1 || le.Uint32(st[0x10588:]) != 2_000_000 {
		t.Fatalf("unexpected RC bounds/limits")
	}
	pr := make(command, processSize)
	p.processEx(pr, b, 10, 500, 3, p.qp, true)
	if le.Uint32(pr[0x9d0:]) != 8_000_000 || le.Uint32(pr[0x10b4:]) != 1 || le.Uint32(pr[0x1674:]) != typeIDR {
		t.Fatalf("process RC/forceKey mismatch: bitrate=%d fk=%d type=%d", le.Uint32(pr[0x9d0:]), le.Uint32(pr[0x10b4:]), le.Uint32(pr[0x1674:]))
	}
}

func TestHEVCCommandLayout6070(t *testing.T) {
	if startAt+hevcStartSize > scalarAt {
		t.Fatalf("HEVC start (%#x) overflows IPC slot (%#x)", hevcStartSize, scalarAt-startAt)
	}
	if hevcProcessSize > processRoom {
		t.Fatalf("HEVC process (%#x) overflows process slot (%#x)", hevcProcessSize, processRoom)
	}
	in := Params{Codec: CodecHEVC, Width: 1920, Height: 1080, FPSNum: 60, FPSDen: 1, GOP: 60, Quality: 65, BitRate: 6_000_000}
	p, err := in.resolve()
	if err != nil {
		t.Fatal(err)
	}
	if p.profile != ProfileHEVCMain || p.levelIDC < 120 {
		t.Fatalf("HEVC profile=%d level=%d", p.profile, p.levelIDC)
	}
	a := dma.New(dma.Region{Base: 0x100_0000_0000, Mem: make([]byte, 256<<20)}).Translated(iovaBase)
	b, err := p.allocate(a)
	if err != nil {
		t.Fatal(err)
	}
	st := make(command, hevcStartSize)
	p.startHEVC(st, b, 20, 400)
	le := binary.LittleEndian
	if le.Uint16(st[0:]) != cmdStartHEVC || le.Uint32(st[0x18:]) != uint32(CodecHEVC) || le.Uint32(st[0x1c:]) != subStart {
		t.Fatalf("HEVC start header mismatch")
	}
	if le.Uint32(st[0xff50:]) != 1 || le.Uint32(st[0xff30:]) != 6_000_000 || le.Uint32(st[0xfcd8:]) != 0x736 || le.Uint32(st[0xfcec:]) != 30 {
		t.Fatalf("HEVC RC mismatch")
	}
	if le.Uint32(st[0x248d0:]) != 1920 || le.Uint32(st[0x248d4:]) != 1080 || st[0x26375] != 1 || st[0x2a60c] != 1 {
		t.Fatalf("HEVC SPS/PPS mismatch: w=%d h=%d sps=%d pps=%d", le.Uint32(st[0x248d0:]), le.Uint32(st[0x248d4:]), st[0x26375], st[0x2a60c])
	}
	if le.Uint32(st[0x248d8:]) != uint32(divUp(1920, 32)) || le.Uint32(st[0x248dc:]) != uint32(divUp(1080, 32)) || le.Uint32(st[0x248f4:]) != 0 || le.Uint32(st[0x248f8:]) != 0 {
		t.Fatalf("HEVC 32x32 CTB / 8-bit depth mismatch")
	}
	if le.Uint32(st[0x2cfbc:]) != 4 || le.Uint32(st[0x2cfbc+4+0x0e0:]) != 0xffffffff {
		t.Fatalf("HEVC short-term RPS list mismatch")
	}
	// Transposed entropy layout: set 0 tile 0 main/aux, set 1 tile 0 main.
	if le.Uint64(st[0xf830:]) != b.entropy[0][0].Bus || le.Uint64(st[0xf830+0x20:]) != b.entropyAux[0][0].Bus || le.Uint64(st[0xf830+8:]) != b.entropy[0][1].Bus {
		t.Fatalf("HEVC entropy transposed layout mismatch")
	}
	if b.hevcExtra[0] == nil || b.hevcExtra[1] == nil || b.hevcTranscoded[0] == nil || b.hevcTranscoded[1] == nil {
		t.Fatalf("HEVC extra/transcoded buffers must have 2 entries")
	}
	if le.Uint64(st[0x5a8+8:]) != b.hevcTranscoded[1].Bus || le.Uint64(st[0xfcc8+8:]) != b.hevcExtra[1].Bus {
		t.Fatalf("HEVC extra/transcoded[1] pointers mismatch")
	}
	pr := make(command, hevcProcessSize)
	p.processHEVC(pr, b, 20, 500, 1, p.qp, true)
	if le.Uint16(pr[0:]) != cmdProcessHEVC || le.Uint32(pr[0x18:]) != uint32(CodecHEVC) || le.Uint32(pr[0x40:]) != hevcSliceBytes || le.Uint32(pr[0x55b0:]) != 0xf68 || le.Uint32(pr[0x55b8:]) != 6_000_000 || le.Uint32(pr[0x5c9c:]) != 1 || le.Uint32(pr[0x625c:]) != typeIDR {
		t.Fatalf("HEVC process mismatch")
	}
	if le.Uint64(pr[0x5a8:]) != b.slots[1].stats.Bus || le.Uint64(pr[0x5a8+8:]) != b.slots[1].stats.Bus+hevcShdrStride {
		t.Fatalf("HEVC shdr_table mismatch")
	}
	if le.Uint32(pr[0x5e78:]) != 1920 || le.Uint32(pr[0x5e88:]) != 1920 {
		t.Fatalf("HEVC input strides mismatch")
	}
	prP := make(command, hevcProcessSize)
	p.processHEVC(prP, b, 20, 600, 1, p.qp, false)
	if prP[0x6524] != 1 || le.Uint32(prP[0x6524+4:]) != 0 || le.Uint32(prP[0x625c:]) != typeP {
		t.Fatalf("HEVC P-frame st_rps selection mismatch")
	}
	if opReplies[cmdStartHEVC] != 0xe04 {
		t.Fatalf("opReplies[cmdStartHEVC] = %#x, want 0xe04", opReplies[cmdStartHEVC])
	}
	h264Hdr := make(command, scalarSize)
	h264Hdr.header(cmdOpen, 10, 100, subOpen)
	if le.Uint32(h264Hdr[0x18:]) != 0 {
		t.Fatalf("H.264 header +0x18 = %d, want 0", le.Uint32(h264Hdr[0x18:]))
	}
	hevcHdr := make(command, scalarSize)
	hevcHdr.headerCodec(cmdOpen, CodecHEVC, 10, 100, subOpen)
	if le.Uint32(hevcHdr[0x18:]) != uint32(CodecHEVC) {
		t.Fatalf("HEVC header +0x18 = %d, want %d", le.Uint32(hevcHdr[0x18:]), CodecHEVC)
	}
}
