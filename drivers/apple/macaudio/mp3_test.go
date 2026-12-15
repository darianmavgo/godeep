package macaudio

import (
	"os"
	"os/exec"
	"testing"
)

func TestMP3Decode(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	path := dir + "/tone.mp3"
	cmd := exec.Command(ffmpeg, "-y", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=0.1",
		"-c:a", "libmp3lame", "-q:a", "7", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, err := Open(f)
	if err != nil {
		t.Fatal(err)
	}
	// One MP3 frame is 1152 samples, and the encoder adds a frame or two
	// of padding around a 0.1 s tone.
	if st.Frames < 4800 || st.Frames > 12000 {
		t.Fatalf("frames %d", st.Frames)
	}
	var energy float64
	n := 0
	for {
		l, r, ok := st.Next()
		if !ok {
			break
		}
		energy += l*l + r*r
		n++
	}
	if n < 4800 || energy == 0 {
		t.Fatalf("decoded %d frames, energy %g", n, energy)
	}

	other := dir + "/other.mp3"
	cmd = exec.Command(ffmpeg, "-y", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=0.05",
		"-c:a", "libmp3lame", "-q:a", "7", other)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	f2, err := os.Open(other)
	if err != nil {
		t.Fatal(err)
	}
	defer f2.Close()
	if _, err := Open(f2); err == nil {
		t.Fatal("44100 Hz MP3 was accepted")
	}
}
