package sh

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"godeep/drivers/apple/macaudio"
	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

// Audio shots are to sound what screenshots are to the screen: what the
// microphone heard, a WAV in godeep.db's table audio_shots. The self-tests
// keep one of everything they play ("selftest NAME.wav", the last run's
// only), so that a boot without a person leaves something to listen to.

const audioShotUsage = `usage: audioshot [SECONDS]     record what the microphone hears (5 seconds)
       audioshot ls | play [ID] | save ID PATH | rm ID`

func init() {
	builtins["audioshot"] = builtin{"audioshot [SECONDS] | ls | play [ID] | save ID PATH | rm ID: record what the microphone hears (kept in godeep.db), or play, export and delete recordings", audioShotCmd}
}

func audioShotCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	usage := errors.New(audioShotUsage)
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	op := ""
	if len(args) > 0 {
		op = args[0]
	}
	var id int64
	if len(args) > 1 {
		if id, err = strconv.ParseInt(args[1], 10, 64); err != nil {
			return usage
		}
	}
	switch {
	case op == "ls" && len(args) == 1:
		all, err := st.AudioShots(ctx)
		if err != nil {
			return err
		}
		w := table(env.out())
		fmt.Fprintln(w, "ID\tLENGTH\tPEAK\tLEVEL\tBYTES\tNAME")
		for _, a := range all {
			fmt.Fprintf(w, "%d\t%.1f s\t%.0f dB\t%.0f dB\t%s\t%s\n", a.ID, a.Length.Seconds(), a.PeakDB, a.RMSDB, size(a.Size), a.Name)
		}
		return w.Flush()
	case op == "play" && len(args) <= 2:
		a, err := st.AudioShot(ctx, id)
		if err != nil {
			return err
		}
		s, rate, err := readWAV(a.WAV)
		if err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "playing %s (%.1f s)\n", a.Name, a.Length.Seconds())
		return playSamples(ctx, env, session, resampled(s, rate))
	case op == "save" && len(args) == 3:
		a, err := st.AudioShot(ctx, id)
		if err != nil {
			return err
		}
		w, rel, err := writable(ctx, env, args[2])
		if err != nil {
			return err
		}
		return w.WriteFile(rel, a.WAV)
	case op == "rm" && len(args) == 2:
		return st.DeleteAudioShot(ctx, id)
	case len(args) > 1:
		return usage
	}
	secs := 5.0
	if op != "" {
		if secs, err = strconv.ParseFloat(strings.TrimSuffix(op, "s"), 64); err != nil || !(secs >= 0.1 && secs <= 600) {
			return usage
		}
	}
	p, err := changePref(ctx, env, "mic", defMic, nil)
	if err != nil {
		return err
	}
	if p.Muted {
		return errors.New("the microphone is muted (mic unmute)")
	}
	rate := 0
	var all []float32
	if err := recordMic(ctx, env, p, func(r int) { rate = r }, func(s []float32) bool {
		all = append(all, s...)
		return float64(len(all)) < secs*float64(rate)
	}); err != nil {
		return err
	}
	a := newAudioShot("Audio shot "+wallNow(env)().In(deskZone()).Format("2006-01-02 at 15.04.05")+".wav", all, rate)
	a.Created = wallNow(env)()
	if id, err = st.AddAudioShot(ctx, a); err != nil {
		return err
	}
	fmt.Fprintf(env.out(), "%d: %s, %.1f s, peak %.0f dB, level %.0f dB\n", id, a.Name, a.Length.Seconds(), a.PeakDB, a.RMSDB)
	return nil
}

func newAudioShot(name string, s []float32, rate int) settings.AudioShot {
	peak, rms := levels(s)
	return settings.AudioShot{Name: name, Length: time.Duration(len(s)) * time.Second / time.Duration(max(rate, 1)), Rate: rate,
		PeakDB: peak, RMSDB: rms, WAV: wavFile(s, rate)}
}

// levels are the highest sample and the average power in dB below full
// scale; silence is -120.
func levels(s []float32) (peak, rms float64) {
	var top, sq float64
	for _, v := range s {
		top = max(top, math.Abs(float64(v)))
		sq += float64(v) * float64(v)
	}
	return decibels(top), decibels(math.Sqrt(sq / float64(max(len(s), 1))))
}

func decibels(v float64) float64 { return 20 * math.Log10(max(v, 1e-6)) }

// readWAV reads what wavFile wrote.
func readWAV(b []byte) (s []float32, rate int, err error) {
	if len(b) < 44 || string(b[:4]) != "RIFF" || string(b[36:40]) != "data" || binary.LittleEndian.Uint16(b[22:]) != 1 || binary.LittleEndian.Uint16(b[34:]) != 16 {
		return nil, 0, errors.New("not a recording of godeep's")
	}
	if rate = int(binary.LittleEndian.Uint32(b[24:])); rate < 1000 || rate > 384000 {
		return nil, 0, fmt.Errorf("a recording at %d Hz", rate)
	}
	for b = b[44:]; len(b) >= 2; b = b[2:] {
		s = append(s, float32(int16(binary.LittleEndian.Uint16(b)))/32767)
	}
	return s, rate, nil
}

// resampled gives samples at the speakers' rate, on both sides.
func resampled(s []float32, rate int) func() (float64, float64, bool) {
	n := 0
	return func() (float64, float64, bool) {
		at := float64(n) * float64(rate) / macaudio.SampleRate
		n++
		i := int(at)
		if i >= len(s) {
			return 0, 0, false
		}
		v := float64(s[i])
		if i+1 < len(s) {
			v += (float64(s[i+1]) - v) * (at - float64(i))
		}
		return v, v, true
	}
}
