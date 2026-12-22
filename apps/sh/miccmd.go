package sh

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"godeep/kernel/proc"
)

// The microphones: desktop.prefs key mic. Everything that listens goes
// through recordMic, so the choice, the level and the mute hold for all.

type micPref struct {
	Input string `json:"input,omitempty"` // a headset's name; "": the built-in ones
	Level int    `json:"level"`           // percent
	Muted bool   `json:"muted"`
}

var defMic = micPref{Level: 100}

func (m micPref) check() error {
	if m.Level < 0 || m.Level > 400 {
		return errors.New("the microphone's level is 0 to 400 percent")
	}
	return nil
}

const builtinMic = "Built-in microphones"

// builtinMics is drivers/apple/aop.Mic.
type builtinMics interface {
	Record(ctx context.Context, f func([]float32) bool) error
	Tune(gain float32, muted bool)
	Format() (channels, rate int)
}

// headsetMics is a USB controller's headsets (drivers/usb/xhci).
type headsetMics interface {
	Microphones() []string
	MicrophoneFormat(name string) (channels, rate int)
	RecordHeadset(ctx context.Context, name string, f func([]float32) bool) error
}

// micNames are the inputs there are now.
func micNames(env Env) []string {
	var out []string
	if env.Dev == nil {
		return nil
	}
	for _, s := range env.Dev.List() {
		if _, ok := s.Service.(builtinMics); ok {
			out = append([]string{builtinMic}, out...)
		}
		if h, ok := s.Service.(headsetMics); ok {
			out = append(out, h.Microphones()...)
		}
	}
	return out
}

// tuneMic hands level and mute to the built-in microphones' driver.
func tuneMic(env Env, p micPref) {
	if m, ok := find[builtinMics](env); ok {
		m.Tune(float32(p.Level)/100, p.Muted)
	}
}

// recordMic passes what the chosen microphone hears to f as one channel,
// until f returns false or ctx ends. Before the first call it gives the
// sample rate to start. A headset that isn't there any more gives way to
// the built-in microphones.
func recordMic(ctx context.Context, env Env, p micPref, start func(rate int), f func([]float32) bool) error {
	names := micNames(env)
	if len(names) == 0 {
		return errors.New("no microphone")
	}
	name := p.Input
	if name == "" || !slices.Contains(names, name) {
		name = names[0]
	}
	if name == builtinMic {
		m, _ := find[builtinMics](env)
		tuneMic(env, p)
		ch, rate := m.Format()
		start(rate)
		return m.Record(ctx, func(s []float32) bool { return f(mono(s, ch)) })
	}
	for _, s := range env.Dev.List() {
		h, ok := s.Service.(headsetMics)
		if !ok || !slices.Contains(h.Microphones(), name) {
			continue
		}
		ch, rate := h.MicrophoneFormat(name)
		start(rate)
		gain := float32(p.Level) / 100
		if p.Muted {
			gain = 0
		}
		return h.RecordHeadset(ctx, name, func(s []float32) bool {
			one := mono(s, ch)
			for i := range one {
				one[i] = min(max(one[i]*gain, -1), 1)
			}
			return f(one)
		})
	}
	return errors.New("no microphone")
}

// mono averages the channels into a slice of its own.
func mono(s []float32, channels int) []float32 {
	if channels < 1 {
		channels = 1
	}
	out := make([]float32, len(s)/channels)
	for i := range out {
		var sum float32
		for _, v := range s[i*channels : (i+1)*channels] {
			sum += v
		}
		out[i] = sum / float32(channels)
	}
	return out
}

// loudness is samples' level as 0 to 100: -60 dB to full scale, without
// the constant part a microphone adds.
func loudness(s []float32) int {
	if len(s) == 0 {
		return 0
	}
	var sum, sq float64
	for _, v := range s {
		sum += float64(v)
		sq += float64(v) * float64(v)
	}
	n := float64(len(s))
	rms := math.Sqrt(max(0, sq/n-(sum/n)*(sum/n)))
	if rms < 1e-6 {
		return 0
	}
	return int(min(max((20*math.Log10(rms)+60)*100/60, 0), 100))
}

const micUsage = `usage: mic                        the microphones and how they are set
       mic input NAME|builtin     which one listens
       mic level PERCENT          0 to 400
       mic mute | mic unmute
       mic meter [SECONDS]        show how loud it is
       mic record SECONDS FILE    into a WAV file`

func init() {
	builtins["mic"] = builtin{"mic [input NAME|builtin | level PERCENT | mute | unmute | meter [SECONDS] | record SECONDS FILE.wav]: the microphone: which one, its level, mute, a meter, recording", micCmd}
}

func (m *micPref) set(args []string, names []string) error {
	bad := errors.New(micUsage)
	switch {
	case len(args) == 1 && (args[0] == "mute" || args[0] == "unmute"):
		m.Muted = args[0] == "mute"
	case len(args) == 2 && args[0] == "level":
		n, err := strconv.Atoi(strings.TrimSuffix(args[1], "%"))
		if err != nil {
			return bad
		}
		m.Level = n
	case len(args) >= 2 && args[0] == "input":
		name := strings.Join(args[1:], " ")
		if name == "builtin" || name == builtinMic {
			m.Input = ""
		} else if !slices.Contains(names, name) {
			return fmt.Errorf("no microphone %q (have: %s)", name, strings.Join(names, ", "))
		} else {
			m.Input = name
		}
	default:
		return bad
	}
	return m.check()
}

func micCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	names := micNames(env)
	if len(args) > 0 && (args[0] == "meter" || args[0] == "record") {
		p, err := changePref(ctx, env, "mic", defMic, nil)
		if err != nil {
			return err
		}
		secs := 10.0
		if len(args) > 1 {
			if secs, err = strconv.ParseFloat(args[1], 64); err != nil || secs <= 0 || secs > 600 {
				return errors.New(micUsage)
			}
		}
		switch {
		case args[0] == "meter" && len(args) <= 2:
			return micMeter(ctx, env, p, secs)
		case args[0] == "record" && len(args) == 3:
			return micRecord(ctx, env, p, secs, args[2])
		}
		return errors.New(micUsage)
	}
	var change func(*micPref) error
	if len(args) > 0 {
		change = func(m *micPref) error { return m.set(args, names) }
	}
	p, err := changePref(ctx, env, "mic", defMic, change)
	if err != nil {
		return err
	}
	tuneMic(env, p)
	in := p.Input
	if in == "" {
		in = builtinMic
	}
	w := table(env.out())
	fmt.Fprintf(w, "microphones\t%s\nlistening\t%s\nlevel\t%d%%\nmuted\t%v\n", orDash(strings.Join(names, ", ")), in, p.Level, p.Muted)
	return w.Flush()
}

func micMeter(ctx context.Context, env Env, p micPref, secs float64) error {
	rate, n, total := 0, 0, 0
	var block []float32
	err := recordMic(ctx, env, p, func(r int) { rate = r }, func(s []float32) bool {
		n, total = n+len(s), total+len(s)
		block = append(block, s...)
		if n >= rate/4 {
			v := loudness(block)
			fmt.Fprintf(env.out(), "%3d %s\n", v, strings.Repeat("#", v/2))
			n, block = 0, block[:0]
		}
		return float64(total) < secs*float64(rate)
	})
	return err
}

func micRecord(ctx context.Context, env Env, p micPref, secs float64, file string) error {
	w, rel, err := writable(ctx, env, file)
	if err != nil {
		return err
	}
	rate := 0
	var all []float32
	if err := recordMic(ctx, env, p, func(r int) { rate = r }, func(s []float32) bool {
		all = append(all, s...)
		return float64(len(all)) < secs*float64(rate)
	}); err != nil {
		return err
	}
	if err := w.WriteFile(rel, wavFile(all, rate)); err != nil {
		return err
	}
	fmt.Fprintf(env.out(), "%s: %v, %d Hz\n", file, (time.Duration(len(all)) * time.Second / time.Duration(max(rate, 1))).Round(time.Millisecond), rate)
	return nil
}

// wavFile is samples as a 16-bit mono WAV file.
func wavFile(s []float32, rate int) []byte {
	var b bytes.Buffer
	le := binary.LittleEndian
	n := uint32(2 * len(s))
	b.WriteString("RIFF")
	b.Write(le.AppendUint32(nil, 36+n))
	b.WriteString("WAVEfmt ")
	h := le.AppendUint32(nil, 16)
	h = le.AppendUint16(h, 1) // PCM
	h = le.AppendUint16(h, 1) // channels
	h = le.AppendUint32(h, uint32(rate))
	h = le.AppendUint32(h, uint32(2*rate))
	h = le.AppendUint16(h, 2)
	h = le.AppendUint16(h, 16)
	b.Write(h)
	b.WriteString("data")
	b.Write(le.AppendUint32(nil, n))
	out := b.Bytes()
	for _, v := range s {
		out = le.AppendUint16(out, uint16(int16(min(max(v, -1), 1)*32767)))
	}
	return out
}
