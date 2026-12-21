package sh

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"godeep/pkg/ai"
)

func TestEncodeWAV16kMonoHeaderAndSamples(t *testing.T) {
	in := []float32{0, 0.5, -0.5, 1.0, -1.0}
	wav := encodeWAV16kMono(in, 1, 16000)

	if len(wav) != 44+2*len(in) {
		t.Fatalf("len(wav) = %d, want %d", len(wav), 44+2*len(in))
	}
	le := binary.LittleEndian
	if string(wav[0:4]) != "RIFF" {
		t.Fatalf("chunk ID = %q, want RIFF", wav[0:4])
	}
	if got := le.Uint32(wav[4:8]); got != uint32(36+2*len(in)) {
		t.Fatalf("RIFF size = %d, want %d", got, 36+2*len(in))
	}
	if string(wav[8:16]) != "WAVEfmt " {
		t.Fatalf("format header = %q, want WAVEfmt ", wav[8:16])
	}
	if got := le.Uint32(wav[16:20]); got != 16 {
		t.Fatalf("fmt size = %d, want 16", got)
	}
	if got := le.Uint16(wav[20:22]); got != 1 {
		t.Fatalf("audio format = %d, want 1 (PCM)", got)
	}
	if got := le.Uint16(wav[22:24]); got != 1 {
		t.Fatalf("channels = %d, want 1", got)
	}
	if got := le.Uint32(wav[24:28]); got != 16000 {
		t.Fatalf("sample rate = %d, want 16000", got)
	}
	if got := le.Uint32(wav[28:32]); got != 32000 {
		t.Fatalf("byte rate = %d, want 32000", got)
	}
	if got := le.Uint16(wav[32:34]); got != 2 {
		t.Fatalf("block align = %d, want 2", got)
	}
	if got := le.Uint16(wav[34:36]); got != 16 {
		t.Fatalf("bits per sample = %d, want 16", got)
	}
	if string(wav[36:40]) != "data" {
		t.Fatalf("data tag = %q, want data", wav[36:40])
	}
	if got := le.Uint32(wav[40:44]); got != uint32(2*len(in)) {
		t.Fatalf("data size = %d, want %d", got, 2*len(in))
	}

	want := []int16{0, 16384, -16384, 32767, -32767}
	for i, w := range want {
		got := int16(le.Uint16(wav[44+2*i:]))
		if got != w {
			t.Errorf("sample[%d] = %d, want %d", i, got, w)
		}
	}
}

func TestEncodeWAV16kMonoDownmix3ChAndDecimate48k(t *testing.T) {
	// 6 frames at 48 kHz, 3 channels (matches drivers/apple/aop.Mic) ->
	// 2 frames at 16 kHz mono.
	// First 3 frames (output sample 0): channel averages are 0.3, 0.3, 0.3 -> 0.3
	// Next 3 frames (output sample 1): channel averages are -0.6, -0.6, -0.6 -> -0.6
	samples := []float32{
		0.0, 0.3, 0.6,
		0.1, 0.3, 0.5,
		0.2, 0.3, 0.4,
		-0.9, -0.6, -0.3,
		-0.6, -0.6, -0.6,
		-0.3, -0.6, -0.9,
	}
	wav := encodeWAV16kMono(samples, 3, 48000)
	if len(wav) != 44+4 {
		t.Fatalf("len(wav) = %d, want 48", len(wav))
	}
	le := binary.LittleEndian
	if got := le.Uint32(wav[24:28]); got != 16000 {
		t.Fatalf("sample rate = %d, want 16000", got)
	}
	s0 := int16(le.Uint16(wav[44:46]))
	s1 := int16(le.Uint16(wav[46:48]))
	want0 := int16(math.Round(0.3 * 32767))
	want1 := int16(math.Round(-0.6 * 32767))
	if absDiff16(s0, want0) > 1 {
		t.Errorf("sample[0] = %d, want ~%d", s0, want0)
	}
	if absDiff16(s1, want1) > 1 {
		t.Errorf("sample[1] = %d, want ~%d", s1, want1)
	}
}

func TestEncodeWAV16kMonoClampingAndNaN(t *testing.T) {
	in := []float32{
		2.5,
		-3.2,
		float32(math.NaN()),
		float32(math.Inf(1)),
		float32(math.Inf(-1)),
	}
	wav := encodeWAV16kMono(in, 1, 16000)
	le := binary.LittleEndian
	want := []int16{32767, -32767, 0, 0, 0}
	for i, w := range want {
		got := int16(le.Uint16(wav[44+2*i:]))
		if got != w {
			t.Errorf("sample[%d] = %d, want %d", i, got, w)
		}
	}
}

func TestEncodeWAV16kMonoGeneralResample(t *testing.T) {
	// 441 samples at 44100 Hz (10 ms) -> 160 samples at 16000 Hz.
	in := make([]float32, 441)
	for i := range in {
		in[i] = 0.25
	}
	wav := encodeWAV16kMono(in, 1, 44100)
	if len(wav) != 44+2*160 {
		t.Fatalf("len(wav) = %d, want %d", len(wav), 44+2*160)
	}
	le := binary.LittleEndian
	want := int16(math.Round(0.25 * 32767))
	for i := range 160 {
		got := int16(le.Uint16(wav[44+2*i:]))
		if absDiff16(got, want) > 1 {
			t.Fatalf("sample[%d] = %d, want ~%d", i, got, want)
		}
	}
}

func TestDictateBuildRequest(t *testing.T) {
	wav := encodeWAV16kMono([]float32{0.1, -0.1}, 1, 16000)
	raw, err := buildDictateRequest("audio/wav", wav)
	if err != nil {
		t.Fatalf("buildDictateRequest: %v", err)
	}
	var doc struct {
		Contents []struct {
			Role  string `json:"role"`
			Parts []struct {
				Text       string `json:"text"`
				InlineData *struct {
					MimeType string `json:"mimeType"`
					Data     string `json:"data"`
				} `json:"inlineData"`
			} `json:"parts"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal request: %v", err)
	}
	if len(doc.Contents) != 1 || doc.Contents[0].Role != "user" {
		t.Fatalf("unexpected contents: %+v", doc.Contents)
	}
	parts := doc.Contents[0].Parts
	if len(parts) != 2 {
		t.Fatalf("len(parts) = %d, want 2", len(parts))
	}
	if parts[0].InlineData == nil || parts[0].InlineData.MimeType != "audio/wav" {
		t.Fatalf("unexpected inlineData: %+v", parts[0].InlineData)
	}
	decoded, err := base64.StdEncoding.DecodeString(parts[0].InlineData.Data)
	if err != nil || string(decoded) != string(wav) {
		t.Fatalf("inlineData roundtrip mismatch (err=%v)", err)
	}
	if parts[1].Text != dictatePrompt {
		t.Fatalf("prompt = %q, want %q", parts[1].Text, dictatePrompt)
	}
}

func TestDictateParseResponse(t *testing.T) {
	t.Run("ok_with_thought_skipped", func(t *testing.T) {
		body := `{
			"candidates": [{
				"finishReason": "STOP",
				"content": {
					"parts": [
						{"text": "internal thinking", "thought": true},
						{"text": "  Hello from GoDeep on M1 Pro. \n"}
					]
				}
			}]
		}`
		got, err := parseDictateResponse([]byte(body), 200)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "Hello from GoDeep on M1 Pro." {
			t.Fatalf("got %q, want %q", got, "Hello from GoDeep on M1 Pro.")
		}
	})

	t.Run("api_error", func(t *testing.T) {
		body := `{"error":{"code":403,"message":"API key not valid","status":"PERMISSION_DENIED"}}`
		_, err := parseDictateResponse([]byte(body), 403)
		if err == nil {
			t.Fatal("expected error")
		}
		var apiErr *ai.APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != 403 {
			t.Fatalf("got %T (%v), want *ai.APIError 403", err, err)
		}
		if !strings.Contains(err.Error(), "API key not valid") {
			t.Fatalf("unexpected error message: %v", err)
		}
	})

	t.Run("empty_candidates", func(t *testing.T) {
		_, err := parseDictateResponse([]byte(`{"candidates":[]}`), 200)
		if err == nil || !strings.Contains(err.Error(), "empty transcription") {
			t.Fatalf("got %v, want empty transcription error", err)
		}
	})

	t.Run("malformed_json", func(t *testing.T) {
		_, err := parseDictateResponse([]byte(`not json`), 502)
		if err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestDictateParseArgsAndMime(t *testing.T) {
	o, err := parseDictateArgs(nil)
	if err != nil || o.seconds != dictateDefaultSeconds || o.file != "" {
		t.Fatalf("default args: %+v, err=%v", o, err)
	}
	o, err = parseDictateArgs([]string{"10s", "-m", "gemini-2.5-flash"})
	if err != nil || o.seconds != 10 || o.model != "gemini-2.5-flash" {
		t.Fatalf("10s args: %+v, err=%v", o, err)
	}
	o, err = parseDictateArgs([]string{"--file", "/ram/voice.mp3"})
	if err != nil || o.file != "/ram/voice.mp3" {
		t.Fatalf("--file args: %+v, err=%v", o, err)
	}
	if _, err := parseDictateArgs([]string{"45"}); err == nil {
		t.Fatal("expected error for duration > 30s")
	}
	if _, err := parseDictateArgs([]string{"0"}); err == nil {
		t.Fatal("expected error for duration <= 0")
	}
	if _, err := parseDictateArgs([]string{"5", "--file", "/ram/a.wav"}); err == nil {
		t.Fatal("expected error combining duration and --file")
	}
	if got := dictateMimeType("/ram/a.MP3"); got != "audio/mp3" {
		t.Fatalf("mime(.MP3) = %q, want audio/mp3", got)
	}
	if got := dictateMimeType("/ram/a.wav"); got != "audio/wav" {
		t.Fatalf("mime(.wav) = %q, want audio/wav", got)
	}
}

func absDiff16(a, b int16) int {
	d := int(a) - int(b)
	if d < 0 {
		return -d
	}
	return d
}
