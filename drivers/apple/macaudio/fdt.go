package macaudio

import (
	"errors"
	"fmt"
	"strings"

	"godeep/drivers/apple/gpio"
	"godeep/drivers/apple/mca"
	"godeep/kernel/fdt"
)

const (
	Compatible     = "apple,j316-macaudio"
	CompatibleBase = "apple,macaudio"

	// ServiceName is the device the shell looks up.
	ServiceName = "sound"

	// SpeakerFE is mca-pcm-1, the secondary frontend. The CPU DAI arguments
	// are the speaker ports, not this cluster.
	SpeakerFE        = 1
	SpeakerBCLKRatio = 256
)

// ErrNoCard is ConfigFromFDT when the tree has no macaudio card.
var ErrNoCard = errors.New("macaudio: no /sound node")

// Amp is one speaker amplifier on the speaker link.
type Amp struct {
	Node     string
	Name     string
	Tweeter  bool
	Slot     int
	IMon     int
	VMon     int
	Shutdown *gpio.Pin
}

// Config is the speaker card resolved from the device tree.
type Config struct {
	FE         int
	Ports      []int
	BCLKRatio  int
	Channels   int
	SlotWidth  int
	SampleBits int

	MCA        string
	ADMAC      string
	TXChannel  int
	NCO        string
	NCOChannel int

	Amps []Amp
}

// Plan is the MCA register program for this card.
func (c Config) Plan() mca.SpeakerPlan {
	return mca.SpeakerPlan{
		FE: c.FE, Ports: append([]int(nil), c.Ports...),
		BCLKRatio: c.BCLKRatio, Channels: c.Channels,
		SlotWidth: c.SlotWidth, SampleBits: c.SampleBits,
	}
}

// ConfigFromFDT reads /sound. The speaker link's codecs are ordered as the
// device tree lists them. Slots alternate left and right across the backends.
func ConfigFromFDT(root *fdt.Node) (Config, error) {
	n := root.Find("/sound")
	if n == nil || (!n.Compatible(Compatible) && !n.Compatible(CompatibleBase)) {
		return Config{}, ErrNoCard
	}
	link := speakerLink(n)
	if link == nil {
		return Config{}, fmt.Errorf("macaudio: %s has no Speakers link", n.Path)
	}
	cpu := childNamed(link, "cpu")
	codec := childNamed(link, "codec")
	if cpu == nil || codec == nil {
		return Config{}, fmt.Errorf("macaudio: %s is missing cpu or codec", link.Path)
	}
	cpus, err := cpu.Refs("sound-dai", "#sound-dai-cells")
	if err != nil || len(cpus) == 0 {
		return Config{}, fmt.Errorf("macaudio: %s: cpu sound-dai: %v", link.Path, err)
	}
	codecs, err := codec.Refs("sound-dai", "#sound-dai-cells")
	if err != nil || len(codecs) == 0 {
		return Config{}, fmt.Errorf("macaudio: %s: codec sound-dai: %v", link.Path, err)
	}
	cfg := Config{
		FE: SpeakerFE, BCLKRatio: SpeakerBCLKRatio,
		SlotWidth: 32, SampleBits: 32, Channels: len(codecs),
	}
	for i, r := range cpus {
		if len(r.Args) < 1 {
			return Config{}, fmt.Errorf("macaudio: %s has no port number", r.Node.Path)
		}
		if i == 0 {
			cfg.MCA = r.Node.Name
		} else if r.Node.Name != cfg.MCA {
			return Config{}, fmt.Errorf("macaudio: speaker ports are on different MCA nodes")
		}
		cfg.Ports = append(cfg.Ports, int(r.Args[0]))
	}
	mcaNode := cpus[0].Node
	if err := cfg.takeClock(mcaNode); err != nil {
		return Config{}, err
	}
	if err := cfg.takeDMA(mcaNode); err != nil {
		return Config{}, err
	}
	slots := AssignSlots(len(codecs), len(cpus))
	if len(slots) != len(codecs) {
		return Config{}, fmt.Errorf("macaudio: %d codecs, %d slots", len(codecs), len(slots))
	}
	for i, r := range codecs {
		name := ""
		if p := r.Node.Strings("sound-name-prefix"); len(p) > 0 {
			name = p[0]
		}
		amp := Amp{
			Node: r.Node.Name, Name: name,
			Tweeter: strings.Contains(name, "Tweeter"),
			Slot:    slots[i],
			IMon:    propOr(r.Node, "ti,imon-slot-no", -1),
			VMon:    propOr(r.Node, "ti,vmon-slot-no", -1),
		}
		pins, err := r.Node.Refs("shutdown-gpios", "#gpio-cells")
		if err != nil {
			return Config{}, fmt.Errorf("macaudio: %s shutdown-gpios: %w", r.Node.Path, err)
		}
		if len(pins) > 0 {
			p, err := gpio.PinFromRef(pins[0])
			if err != nil {
				return Config{}, fmt.Errorf("macaudio: %s: %w", r.Node.Path, err)
			}
			amp.Shutdown = &p
		}
		cfg.Amps = append(cfg.Amps, amp)
	}
	return cfg, nil
}

func (c *Config) takeClock(mcaNode *fdt.Node) error {
	clks, err := mcaNode.Refs("clocks", "#clock-cells")
	if err != nil || len(clks) <= c.FE || len(clks[c.FE].Args) < 1 {
		return fmt.Errorf("macaudio: %s has no NCO clock for cluster %d", mcaNode.Path, c.FE)
	}
	c.NCO = clks[c.FE].Node.Name
	c.NCOChannel = int(clks[c.FE].Args[0])
	return nil
}

func (c *Config) takeDMA(mcaNode *fdt.Node) error {
	names := mcaNode.Strings("dma-names")
	dmas, err := mcaNode.Refs("dmas", "#dma-cells")
	if err != nil {
		return fmt.Errorf("macaudio: %s dmas: %w", mcaNode.Path, err)
	}
	want := fmt.Sprintf("tx%da", c.FE)
	for i, name := range names {
		if name != want {
			continue
		}
		if i >= len(dmas) || len(dmas[i].Args) < 1 {
			return fmt.Errorf("macaudio: %s dma %s has no channel", mcaNode.Path, want)
		}
		c.ADMAC = dmas[i].Node.Name
		c.TXChannel = int(dmas[i].Args[0])
		return nil
	}
	return fmt.Errorf("macaudio: %s has no %s DMA", mcaNode.Path, want)
}

// AssignSlots maps codecs onto TDM slots. The first half of each backend's
// codecs take the left slots (0, 2, 4, …) and the next half take the right
// slots (1, 3, 5, …). Six codecs and two backends are [0, 2, 4, 1, 3, 5].
func AssignSlots(ncodecs, nbes int) []int {
	if ncodecs <= 0 {
		return nil
	}
	if nbes < 1 {
		nbes = 1
	}
	per := ncodecs / nbes
	if per < 1 {
		per = ncodecs
	}
	leftMask := 0
	for i := 0; i < ncodecs; i += 2 {
		leftMask = leftMask<<2 | 1
	}
	left := maskSlots(uint32(leftMask), per)
	right := maskSlots(uint32(leftMask<<1), per)
	out := make([]int, 0, ncodecs)
	for g := 0; g < nbes && len(out) < ncodecs; g++ {
		bits := left
		if g%2 == 1 {
			bits = right
		}
		for i := 0; i < per && len(out) < ncodecs && i < len(bits); i++ {
			out = append(out, bits[i])
		}
	}
	return out
}

func maskSlots(mask uint32, n int) []int {
	var s []int
	for bit := 0; len(s) < n && bit < 32; bit++ {
		if mask&(1<<uint(bit)) != 0 {
			s = append(s, bit)
		}
	}
	return s
}

func speakerLink(n *fdt.Node) *fdt.Node {
	for _, c := range n.Children {
		if s := c.Strings("link-name"); len(s) > 0 && s[0] == "Speakers" {
			return c
		}
	}
	return nil
}

func childNamed(n *fdt.Node, name string) *fdt.Node {
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func propOr(n *fdt.Node, prop string, missing int) int {
	v := n.U32s(prop)
	if len(v) != 1 {
		return missing
	}
	return int(v[0])
}
