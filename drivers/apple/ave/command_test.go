package ave

import (
	"crypto/sha256"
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
	{"c1", Params{640, 480, 30, 1, 4, 50, Main, 0, false}, []string{
		"d1b0cfc82b1ebdb7b02356e9bc08198b8091b198f51abb18224f40e8820a06ec",
		"efba9fd9f45884aade5c005b175228d37b07fc170995b100e67f9b27beb49f79",
		"1364abc29fcfe67d1845aa1d05b11935649eba57880cae6c88dc2c40c7ee76ba",
		"1d036aecb7c14ff4cbe38bd815c0f8777e4389e8a9594a8dc31db2e1082936a2",
		"299cac4840d55f9031e6ba5a678572d169a4453addaea7f5166cfbbd3d786478",
		"8b811aea1e1be51966a33e9b0d8c91421bf5b9a3ccea18410aa7a97d90db08e0",
		"46cf9a80ede1c7ee3cb85ad5d3c34b49a8786e7bb020cd8af66c53de6fe311db",
	}},
	{"c2", Params{1920, 1080, 60, 1, 30, 70, High, 0, false}, []string{
		"e83f8aced9ae4437ac143d614b4e309839e99970323ffbc923f2e1ce4b7090d9",
		"9801ceae86e8ed170b0ca66732af423ac80fe7c82d2cab33813e41275038122b",
		"49592df6abfb902b34fd5143000c8fa44475ded00f09f6b33bbccecde94be7f2",
		"fd2959b6147ff154dc3cacc2370d9e183367d3ff16b474980ca9a4d51b20f4ec",
	}},
	{"c3", Params{704, 496, 30000, 1001, 2, 90, Baseline, 0, false}, []string{
		"9a372728f1964a23c707193963f065ef856b4e584e86a53983b029bd010bed7a",
		"787ed4a8c378bf454a7e5f1e026aec902f91d3842d0f8566bdd51a8abe252557",
		"623664082ba39333c9b57ed3311b78fef4606501aab9b46f2158674520a50c8f",
		"10470b666e768551638be9e27df67e5da0b696e0fe2d98def9aaf5340a588876",
		"c26e3f623e701b11dd66b30062f9c18afec0f421d7d3ac8872dd27940533786c",
	}},
	{"c4", Params{320, 240, 25, 1, 1, 30, Main, 0, false}, []string{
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
