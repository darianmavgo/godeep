package sh

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"godeep/kernel/proc"
	"godeep/pkg/ai"
)

const (
	dictateSampleRate     = 16000
	dictateDefaultSeconds = 5.0
	dictateMaxSeconds     = 30.0
	dictatePrompt         = "Transcribe the spoken audio verbatim. Return only the transcription text with no commentary."
	dictateFallbackModel  = "gemini-2.5-flash"
	dictateMaxAudioBytes  = 20 << 20 // 20 MiB Gemini inlineData limit
)

const dictateUsage = `usage: dictate [SECONDS] [-m MODEL]       record from the microphone (default 5s, max 30s), transcribe via Gemini, print and copy to clipboard
       dictate --file PATH [-m MODEL]     transcribe an existing WAV/MP3 audio file from VFS`

func init() {
	builtins["dictate"] = builtin{
		"dictate [SECONDS | --file PATH] [-m MODEL]: speech-to-text via microphone and Gemini; prints and copies to clipboard (F5)",
		dictateCmd,
	}
}

type dictateOpts struct {
	seconds    float64
	hasSeconds bool
	file       string
	model      string
	help       bool
}

func parseDictateArgs(args []string) (dictateOpts, error) {
	o := dictateOpts{seconds: dictateDefaultSeconds}
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("dictate: %s needs a value", a)
			}
			i++
			return args[i], nil
		}
		var err error
		switch a {
		case "-h", "--help":
			o.help = true
			return o, nil
		case "-f", "--file":
			o.file, err = next()
			if err != nil {
				return o, err
			}
			if strings.TrimSpace(o.file) == "" {
				return o, errors.New("dictate: --file needs a path")
			}
		case "-m", "--model":
			o.model, err = next()
			if err != nil {
				return o, err
			}
		default:
			if strings.HasPrefix(a, "-") {
				return o, fmt.Errorf("dictate: unknown flag %q\n%s", a, dictateUsage)
			}
			if o.hasSeconds {
				return o, errors.New(dictateUsage)
			}
			secs, err := strconv.ParseFloat(strings.TrimSuffix(a, "s"), 64)
			if err != nil || math.IsNaN(secs) || math.IsInf(secs, 0) || secs <= 0 || secs > dictateMaxSeconds {
				return o, fmt.Errorf("dictate: duration must be between 0 and %.0f seconds", dictateMaxSeconds)
			}
			o.seconds = secs
			o.hasSeconds = true
		}
	}
	if o.file != "" && o.hasSeconds {
		return o, errors.New("dictate: cannot combine --file with recording duration")
	}
	return o, nil
}

func dictateMimeType(filePath string) string {
	switch strings.ToLower(path.Ext(filePath)) {
	case ".mp3":
		return "audio/mp3"
	case ".aac", ".m4a":
		return "audio/aac"
	case ".ogg", ".oga":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	case ".wav", ".wave":
		return "audio/wav"
	default:
		return "audio/wav"
	}
}

// encodeWAV16kMono downmixes interleaved multi-channel PCM samples to mono,
// resamples from srcRate to 16 kHz, clamps to [-1, 1], and encodes a standard
// 44-byte RIFF/WAVE 16-bit PCM header followed by little-endian samples.
func encodeWAV16kMono(samples []float32, srcChannels, srcRate int) []byte {
	if srcChannels < 1 {
		srcChannels = 1
	}
	if srcRate <= 0 {
		srcRate = dictateSampleRate
	}

	nFrames := len(samples) / srcChannels
	monoBuf := make([]float32, nFrames)
	if srcChannels == 1 {
		for i := range nFrames {
			v := samples[i]
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				v = 0
			}
			monoBuf[i] = v
		}
	} else {
		inv := float32(1.0 / float64(srcChannels))
		for i := range nFrames {
			var sum float32
			base := i * srcChannels
			for c := range srcChannels {
				v := samples[base+c]
				if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
					v = 0
				}
				sum += v
			}
			monoBuf[i] = sum * inv
		}
	}

	var resampled []float32
	switch {
	case len(monoBuf) == 0 || srcRate == dictateSampleRate:
		resampled = monoBuf
	case srcRate > dictateSampleRate && srcRate%dictateSampleRate == 0:
		// Integer decimation (e.g. 48 kHz -> 16 kHz, factor 3) with boxcar averaging.
		factor := srcRate / dictateSampleRate
		outLen := len(monoBuf) / factor
		resampled = make([]float32, outLen)
		inv := float32(1.0 / float64(factor))
		for i := range outLen {
			var sum float32
			base := i * factor
			for j := range factor {
				sum += monoBuf[base+j]
			}
			resampled[i] = sum * inv
		}
	default:
		// Linear interpolation for non-integer rate ratios (e.g. 44.1 kHz -> 16 kHz).
		outLen := int(int64(len(monoBuf)) * dictateSampleRate / int64(srcRate))
		resampled = make([]float32, outLen)
		last := len(monoBuf) - 1
		step := float64(srcRate) / float64(dictateSampleRate)
		for i := range outLen {
			pos := float64(i) * step
			idx := int(pos)
			if idx >= last {
				resampled[i] = monoBuf[last]
				continue
			}
			frac := float32(pos - float64(idx))
			resampled[i] = monoBuf[idx]*(1-frac) + monoBuf[idx+1]*frac
		}
	}

	dataBytes := uint32(2 * len(resampled))
	out := make([]byte, 44+dataBytes)
	le := binary.LittleEndian

	copy(out[0:4], "RIFF")
	le.PutUint32(out[4:8], 36+dataBytes)
	copy(out[8:16], "WAVEfmt ")
	le.PutUint32(out[16:20], 16)                    // PCM fmt chunk size
	le.PutUint16(out[20:22], 1)                     // PCM format
	le.PutUint16(out[22:24], 1)                     // 1 channel (mono)
	le.PutUint32(out[24:28], dictateSampleRate)     // 16000 Hz
	le.PutUint32(out[28:32], dictateSampleRate*2)   // byte rate
	le.PutUint16(out[32:34], 2)                     // block align
	le.PutUint16(out[34:36], 16)                    // bits per sample
	copy(out[36:40], "data")
	le.PutUint32(out[40:44], dataBytes)

	for i, s := range resampled {
		v := float64(s)
		if math.IsNaN(v) || math.IsInf(v, 0) {
			v = 0
		}
		v = min(max(v, -1), 1)
		le.PutUint16(out[44+2*i:], uint16(int16(math.Round(v*32767))))
	}
	return out
}

func buildDictateRequest(mimeType string, audio []byte) ([]byte, error) {
	if mimeType == "" {
		mimeType = "audio/wav"
	}
	payload := map[string]any{
		"contents": []map[string]any{
			{
				"role": "user",
				"parts": []map[string]any{
					{
						"inlineData": map[string]any{
							"mimeType": mimeType,
							"data":     base64.StdEncoding.EncodeToString(audio),
						},
					},
					{
						"text": dictatePrompt,
					},
				},
			},
		},
		"generationConfig": map[string]any{
			"temperature":     0,
			"maxOutputTokens": 2048,
		},
	}
	return json.Marshal(payload)
}

func parseDictateResponse(body []byte, status int) (string, error) {
	resp, err := ai.ParseGeminiResponse(body, status)
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(resp.Text)
	if text == "" {
		return "", errors.New("dictate: empty transcription")
	}
	return text, nil
}

// transcribeWAV sends a 16 kHz mono WAV recording to Gemini generateContent
// and returns the verbatim transcription text.
func transcribeWAV(ctx context.Context, client *http.Client, apiKey string, wav []byte) (string, error) {
	return transcribeAudio(
		ctx, client,
		ai.DefaultBaseURL(ai.ProviderAntigravity),
		ai.DefaultModel(ai.ProviderAntigravity),
		ai.Credential{Kind: "api_key", Token: apiKey},
		"audio/wav", wav,
	)
}

func transcribeAudio(ctx context.Context, client *http.Client, baseURL, model string, cred ai.Credential, mimeType string, audio []byte) (string, error) {
	if len(audio) == 0 {
		return "", errors.New("dictate: no audio data")
	}
	if len(audio) > dictateMaxAudioBytes {
		return "", fmt.Errorf("dictate: audio exceeds %d MiB inline limit", dictateMaxAudioBytes>>20)
	}
	base := strings.TrimRight(baseURL, "/")
	if base == "" {
		base = ai.DefaultBaseURL(ai.ProviderAntigravity)
	}
	if model == "" {
		model = ai.DefaultModel(ai.ProviderAntigravity)
	}
	model = strings.TrimPrefix(model, "models/")
	endpoint := base + "/v1beta/models/" + url.PathEscape(model) + ":generateContent"

	reqBody, err := buildDictateRequest(mimeType, audio)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "godeep-dictate")
	if cred.Kind == "oauth" {
		req.Header.Set("Authorization", "Bearer "+cred.Token)
		if cred.QuotaProject != "" {
			req.Header.Set("x-goog-user-project", cred.QuotaProject)
		}
	} else if cred.Token != "" {
		req.Header.Set("x-goog-api-key", cred.Token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("dictate: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", fmt.Errorf("dictate: read response: %w", err)
	}
	return parseDictateResponse(body, resp.StatusCode)
}

func dictateTranscribe(ctx context.Context, env Env, mimeType string, audio []byte, flagModel string) (string, error) {
	cred, _, err := aiLoadAntigravity(ctx, env)
	if err != nil {
		return "", fmt.Errorf("dictate: %w (store a Gemini API key with: secrets set GEMINI_API_KEY)", err)
	}
	cl, cleanup, err := aiHTTPClient(ctx, env)
	if err != nil {
		return "", fmt.Errorf("dictate: %w", err)
	}
	defer cleanup()

	baseURL := aiResolveBaseURL(ctx, env, ai.ProviderAntigravity)
	model := aiResolveModel(ctx, env, ai.ProviderAntigravity, flagModel)
	text, err := transcribeAudio(ctx, cl, baseURL, model, cred, mimeType, audio)
	if err != nil && flagModel == "" && model != dictateFallbackModel {
		var apiErr *ai.APIError
		if errors.As(err, &apiErr) && (apiErr.StatusCode == 404 || apiErr.StatusCode == 429 || apiErr.StatusCode == 503) {
			text, err = transcribeAudio(ctx, cl, baseURL, dictateFallbackModel, cred, mimeType, audio)
		}
	}
	if err != nil {
		var apiErr *ai.APIError
		if errors.As(err, &apiErr) && (apiErr.StatusCode == 401 || apiErr.StatusCode == 403) {
			return "", fmt.Errorf("%w (store a Gemini API key with: secrets set GEMINI_API_KEY)", err)
		}
		return "", err
	}
	return text, nil
}

// dictateRecord captures up to secs seconds of audio from the active
// microphone (drivers/apple/aop.Mic or USB headset via recordMic) and returns
// a 16 kHz mono 16-bit PCM WAV. If recCtx is canceled early (e.g. second F5
// press) after audio was captured, it returns the captured audio without error.
func dictateRecord(recCtx context.Context, env Env, p micPref, secs float64) ([]byte, error) {
	rate := 0
	var all []float32
	err := recordMic(recCtx, env, p, func(r int) { rate = r }, func(s []float32) bool {
		all = append(all, s...)
		return float64(len(all)) < secs*float64(rate)
	})
	if err != nil {
		if errors.Is(err, context.Canceled) && len(all) > 0 && rate > 0 {
			return encodeWAV16kMono(all, 1, rate), nil
		}
		return nil, err
	}
	if len(all) == 0 || rate <= 0 {
		return nil, errors.New("dictate: microphone captured no audio")
	}
	return encodeWAV16kMono(all, 1, rate), nil
}

func dictateCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	o, err := parseDictateArgs(args)
	if err != nil {
		return err
	}
	if o.help {
		fmt.Fprintln(env.out(), dictateUsage)
		return nil
	}

	var audio []byte
	mimeType := "audio/wav"
	if o.file != "" {
		audio, err = readShellFile(ctx, env, o.file)
		if err != nil {
			return fmt.Errorf("dictate: %w", err)
		}
		mimeType = dictateMimeType(o.file)
	} else {
		p, err := changePref(ctx, env, "mic", defMic, nil)
		if err != nil {
			p = defMic
		}
		audio, err = dictateRecord(ctx, env, p, o.seconds)
		if err != nil {
			return err
		}
	}

	text, err := dictateTranscribe(ctx, env, mimeType, audio, o.model)
	if err != nil {
		return err
	}
	_ = copyClipboard(ctx, env, "", []byte(text))
	fmt.Fprintln(env.out(), text)
	return nil
}

// dictateKey handles the MacBook F5 dictation key on the desktop. Pressing F5
// starts recording from the microphone; pressing F5 again while listening
// stops recording early and transcribes immediately. The transcript is copied
// to the clipboard and shown in a desktop banner.
func (dk *desktop) dictateKey(ctx context.Context) {
	dk.mu.Lock()
	if dk.dictateStop != nil {
		stop := dk.dictateStop
		dk.dictateStop = nil
		dk.mu.Unlock()
		stop()
		return
	}
	recCtx, stopRec := context.WithCancel(ctx)
	dk.dictateStop = stopRec
	dk.mu.Unlock()

	dk.house.banner("Dictation", fmt.Sprintf("Listening (%.0fs, F5 to stop)…", dictateDefaultSeconds))
	dk.parent.Go(func(context.Context) {
		defer func() {
			stopRec()
			dk.mu.Lock()
			if dk.dictateStop != nil {
				dk.dictateStop = nil
			}
			dk.mu.Unlock()
		}()
		p, err := changePref(ctx, dk.env, "mic", defMic, nil)
		if err != nil {
			p = defMic
		}
		wav, err := dictateRecord(recCtx, dk.env, p, dictateDefaultSeconds)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			dk.house.banner("Dictation", err.Error())
			return
		}
		dk.house.banner("Dictation", "Transcribing…")
		text, err := dictateTranscribe(ctx, dk.env, "audio/wav", wav, "")
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			dk.house.banner("Dictation", err.Error())
			return
		}
		_ = copyClipboard(ctx, dk.env, "", []byte(text))
		shown := text
		if len(shown) > 120 {
			shown = shown[:117] + "..."
		}
		dk.house.banner("Dictation (copied)", shown)
	})
}
