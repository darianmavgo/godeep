package content

import (
	"fmt"
	"testing"

	"godeep/board/speakers"
)

// A page's AudioContext has the rate of the computer's sound, or the one it asks for.
func TestAudioContextRate(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body></body>`)
	evals(t, p, [][2]string{
		{`new AudioContext().sampleRate`, fmt.Sprint(speakers.DeviceRate())},
		{`new AudioContext({ sampleRate: 8000 }).sampleRate`, "8000"},
		{`new AudioContext().baseLatency`, "0.01"},
	})
}
