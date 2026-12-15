package audio

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestSpeakerStatusLine(t *testing.T) {
	tw := NewTAS2764(nil, 0x3a, 2)
	tw.UseSpeaker(true, 8, 10)
	tw.mu.Lock()
	tw.safe = true
	tw.mu.Unlock()
	line := tw.Devices()[0]
	for _, want := range []string{"tweeter", "800 Hz", "gain 15", "-20 dB", "shutdown until play"} {
		if !strings.Contains(line, want) {
			t.Fatalf("tweeter line %q missing %q", line, want)
		}
	}
	wf := NewTAS2764(nil, 0x38, 0)
	wf.UseSpeaker(false, 0, 2)
	wf.mu.Lock()
	wf.safe = true
	wf.mu.Unlock()
	line = wf.Devices()[0]
	for _, want := range []string{"woofer", "2 Hz", "shutdown until play"} {
		if !strings.Contains(line, want) {
			t.Fatalf("woofer line %q missing %q", line, want)
		}
	}

	tw.mu.Lock()
	tw.safe = false
	tw.mu.Unlock()
	var got string
	tw.log = func(format string, args ...any) {
		got = fmt.Sprintf(format, args...)
	}
	if err := tw.SetActive(context.Background(), true); err == nil || got == "" {
		t.Fatalf("unmute err %v log %q", err, got)
	}
	if !strings.Contains(got, "unmute refused") || !strings.Contains(got, "0x3a") {
		t.Fatalf("refusal log %q", got)
	}
}

func TestGainAndHPF(t *testing.T) {
	if got := GainReg(0x28); got != 0x1e {
		t.Fatalf("gain = %#x, want 0x1e", got)
	}
	if HPFReg(0xf8, HPFTweeter) != 0xfe || HPFReg(0xf8, HPFWoofer) != 0xf9 {
		t.Fatalf("hpf tweak %#x woofer %#x", HPFReg(0xf8, HPFTweeter), HPFReg(0xf8, HPFWoofer))
	}
	if DVCForDB(-20) != SafeDVC || SafeDVC != 40 {
		t.Fatalf("dvc = %d", DVCForDB(-20))
	}
	if OCEReg(0x03) != 0x23 {
		t.Fatalf("oce = %#x", OCEReg(0x03))
	}
}

func TestSpeakerProgramSafety(t *testing.T) {
	ops := SpeakerProgram(2, true, 0, 2)
	var bop []byte
	sawDVC, sawActive, sawThermal := false, false, false
	cfg := map[byte]byte{}
	for _, op := range ops {
		if op.Page == 0 && op.Reg == tasRegPwrCtl && op.Mask == 0 {
			if op.Val&7 == 0 {
				sawActive = true
			}
			if op.Val != PWRShutdown {
				t.Fatalf("init power write %#x", op.Val)
			}
		}
		if op.Page == 0 && op.Reg == tasRegDVC && op.Mask == 0 {
			sawDVC = true
			if op.Val < SafeDVC {
				t.Fatalf("dvc %#x is louder than -20 dB", op.Val)
			}
		}
		if op.Page == 1 && op.Reg == 0x47 {
			sawThermal = true
		}
		if op.Page == 0 && op.Reg >= tasRegBOP && op.Reg < tasRegBOP+byte(len(sn012776BOP)) && op.Mask == 0 {
			bop = append(bop, op.Val)
		}
		if op.Page == 0 && op.Mask == 0 {
			cfg[op.Reg] = op.Val
		}
	}
	if sawActive {
		t.Fatal("init writes the active power mode")
	}
	if !sawDVC {
		t.Fatal("init does not set the digital volume")
	}
	if sawThermal {
		t.Fatal("thermal quirk is in the program")
	}
	if len(bop) != 24 || bop[0] != 0x01 || bop[len(bop)-1] != 0xe6 {
		t.Fatalf("bop = %x", bop)
	}
	if cfg[tasRegTDMCfg2] != 0x1e || cfg[tasRegTDMCfg1] != 0x03 || cfg[tasRegCFG0] != 0x08 || cfg[tasRegCFG3] != 0x22 {
		t.Fatalf("tdm cfg0 %#x cfg1 %#x cfg2 %#x cfg3 %#x", cfg[tasRegCFG0], cfg[tasRegTDMCfg1], cfg[tasRegTDMCfg2], cfg[tasRegCFG3])
	}
	if cfg[tasRegCFG5] != 0x42 || cfg[tasRegCFG6] != 0x40 {
		t.Fatalf("sense v %#x i %#x", cfg[tasRegCFG5], cfg[tasRegCFG6])
	}
	// Quirks 0-5: noise gate, the page-6 block, and the 0xfd page.
	var gate, page6, pagefd bool
	for _, op := range ops {
		if op.Page == 0 && op.Reg == 0x35 && op.Val == 0xb0 {
			gate = true
		}
		if op.Page == 6 && op.Reg == 0x16 && op.Val == 0xaa {
			page6 = true
		}
		if op.Page == 0xfd && op.Reg == 0x6d && op.Val == 0x0f {
			pagefd = true
		}
	}
	if !gate || !page6 || !pagefd {
		t.Fatalf("quirks gate %v page6 %v pagefd %v", gate, page6, pagefd)
	}
	woofer := SpeakerProgram(0, false, -1, -1)
	for _, op := range woofer {
		if op.Reg == tasRegCFG5 || op.Reg == tasRegCFG6 {
			t.Fatal("missing sense slots still programmed")
		}
		if op.Reg == tasRegHPF && op.Val != HPFWoofer {
			t.Fatalf("woofer hpf %d", op.Val)
		}
	}
}
