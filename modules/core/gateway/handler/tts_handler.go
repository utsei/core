package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	defaultTTSVoice    = "en-GB-SoniaNeural"
	defaultKokoroVoice = "bf_emma"
	defaultKokoroSpeed = 1.0
	ttsRequestTimeout  = 45 * time.Second
	fullAttemptTimeout = 25 * time.Second
	sentenceTimeout    = 20 * time.Second
	maxTTSAudioBytes   = 20 << 20
	maxTTSSegments     = 12
)

var (
	errEdgeUnavailable   = errors.New("Edge TTS did not finish sending audio")
	errPartialSpeech     = errors.New("Edge TTS skipped some sentences")
	errKokoroUnavailable = errors.New("go-kokoro-tts server is unreachable")
	errKokoroConfig      = errors.New("KOKORO_GRPC_ADDR or KOKORO_BIN is required when TTS_PROVIDER=kokoro")
	sentenceBoundary     = regexp.MustCompile(`[.!?]+["'”’)]*(?:[ \t]+|$)|\n+`)
)

// TTSConfig configures speech synthesis providers for /api/v1/tts.
type TTSConfig struct {
	Provider           string
	DisableAutoProsody bool
	ProsodyStrength    float64
	EdgeTTSBinary      string
	EdgeTTSVoice       string
	KokoroGRPCAddr     string
	KokoroBin          string
	KokoroVoice        string
	KokoroLang         string
	KokoroSpeed        float64
	KokoroModel        string
	KokoroLib          string
	KokoroVoiceDir     string
	KokoroVocab        string
}

type speechAudio struct {
	Data           []byte
	ContentType    string
	Provider       string
	Emotion        string
	PitchSemitones float64
	VolumeDB       float64
}

type speechSynthesizer func(context.Context, string) ([]byte, error)
type providerSynthesizer func(context.Context, ttsRequest) (speechAudio, error)

func normalizeProsodyOptions(cfg TTSConfig) (autoProsody bool, strength float64) {
	strength = cfg.ProsodyStrength
	if strength <= 0 {
		strength = 1.0
	}
	return !cfg.DisableAutoProsody, clampFloat(strength, 0.0, 1.5)
}

func NewTTSHandler(binary, voice string) http.Handler {
	return NewTTSHandlerWithConfig(TTSConfig{
		Provider:      "edge",
		EdgeTTSBinary: binary,
		EdgeTTSVoice:  voice,
	})
}

func NewTTSHandlerWithConfig(cfg TTSConfig) http.Handler {
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if provider == "" {
		provider = "auto"
	}
	autoProsody, strength := normalizeProsodyOptions(cfg)
	edgeSynth := newEdgeSynthesizerWithOptions(cfg.EdgeTTSBinary, cfg.EdgeTTSVoice, autoProsody, strength)

	buildKokoro := func() (providerSynthesizer, error) {
		if addr := strings.TrimSpace(cfg.KokoroGRPCAddr); addr != "" {
			return newKokoroGRPCSynthesizer(cfg, addr)
		}
		if bin := strings.TrimSpace(cfg.KokoroBin); bin != "" {
			return newKokoroCLISynthesizer(cfg, bin), nil
		}
		return nil, errKokoroConfig
	}

	switch provider {
	case "edge":
		return ttsHandler(edgeSynth)
	case "kokoro":
		kokoroSynth, err := buildKokoro()
		if err != nil {
			cfgErr := err
			return ttsHandler(func(_ context.Context, _ ttsRequest) (speechAudio, error) {
				return speechAudio{}, cfgErr
			})
		}
		return ttsHandler(kokoroSynth)
	default:
		kokoroSynth, err := buildKokoro()
		if err != nil {
			if !errors.Is(err, errKokoroConfig) {
				log.Printf("utsei/core: go-kokoro-tts disabled (%v), using Edge TTS", err)
			}
			return ttsHandler(edgeSynth)
		}
		return ttsHandler(func(ctx context.Context, req ttsRequest) (speechAudio, error) {
			audio, err := kokoroSynth(ctx, req)
			if err == nil || ctx.Err() != nil || (!errors.Is(err, errKokoroUnavailable) && !errors.Is(err, exec.ErrNotFound)) {
				return audio, err
			}
			log.Printf("utsei/core: go-kokoro-tts unavailable (%v), falling back to Edge TTS", err)
			fallback, edgeErr := edgeSynth(ctx, req)
			if errors.Is(edgeErr, exec.ErrNotFound) {
				return speechAudio{}, err
			}
			return fallback, edgeErr
		})
	}
}

func newEdgeSynthesizer(binary, voice string) providerSynthesizer {
	return newEdgeSynthesizerWithOptions(binary, voice, true, 1.0)
}

func newEdgeSynthesizerWithOptions(binary, voice string, autoProsody bool, strength float64) providerSynthesizer {
	baseVoice := strings.TrimSpace(voice)
	if baseVoice == "" {
		baseVoice = defaultTTSVoice
	}
	if strings.TrimSpace(binary) == "" {
		binary = "edge-tts"
	}
	return func(ctx context.Context, req ttsRequest) (speechAudio, error) {
		params := resolveTTSParamsWithOptions(req, baseVoice, "", 1.0, autoProsody, strength)
		args := buildEdgeTTSArgs(params)
		generate := func(ctx context.Context, text string) ([]byte, error) {
			cmdArgs := append(append([]string(nil), args...), "--text="+text, "--write-media", "-")
			audio, err := exec.CommandContext(ctx, binary, cmdArgs...).Output()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				detail := lastStderrLine(exitErr.Stderr)
				if isTemporaryEdgeError(exitErr.Stderr) {
					if detail != "" {
						return nil, fmt.Errorf("%w: %s", errEdgeUnavailable, detail)
					}
					return nil, errEdgeUnavailable
				}
				if detail != "" {
					return nil, fmt.Errorf("%w: %s", err, detail)
				}
			}
			if err == nil && len(audio) == 0 {
				return nil, errEdgeUnavailable
			}
			return audio, err
		}
		audio, err := synthesizeSpeech(ctx, params.Text, generate)
		return speechAudio{
			Data:        audio,
			ContentType: "audio/mpeg",
			Provider:    "edge",
			Emotion:     params.Emotion,
		}, err
	}
}

func buildEdgeTTSArgs(params ttsParams) []string {
	args := []string{"--no-progress", "--voice", params.Voice}
	if rate := edgeRateArg(params.Speed); rate != 0 {
		args = append(args, fmt.Sprintf("--rate=%+d%%", rate))
	}
	if pitch := edgePitchHzArg(params.PitchSemitones); pitch != 0 {
		args = append(args, fmt.Sprintf("--pitch=%+dHz", pitch))
	}
	if volume := edgeVolumePercentArg(params.VolumeDB); volume != 0 {
		args = append(args, fmt.Sprintf("--volume=%+d%%", volume))
	}
	return args
}

func lastStderrLine(stderr []byte) string {
	lines := strings.Split(strings.TrimSpace(string(stderr)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

func isTemporaryEdgeError(stderr []byte) bool {
	return bytes.Contains(stderr, []byte("edge_tts.exceptions.ConnectionClosedBeforeAudio:")) ||
		bytes.Contains(stderr, []byte("edge_tts.exceptions.NoAudioReceived:")) ||
		bytes.Contains(stderr, []byte("edge_tts.exceptions.IncompleteAudio:"))
}

func synthesizeSpeech(ctx context.Context, text string, generate speechSynthesizer) ([]byte, error) {
	try := func(text string, timeout time.Duration) ([]byte, error) {
		attempt, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return generate(attempt, text)
	}
	audio, err := try(text, fullAttemptTimeout)
	if err == nil || ctx.Err() != nil || (!errors.Is(err, errEdgeUnavailable) && !errors.Is(err, context.DeadlineExceeded)) {
		return audio, err
	}

	sentences := splitSentences(text)
	if len(sentences) == 1 {
		return try(text, sentenceTimeout)
	}

	var recovered []byte
	played := 0
	for _, sentence := range sentences {
		if ctx.Err() != nil {
			break
		}
		clip, clipErr := try(sentence, sentenceTimeout)
		if clipErr == nil {
			// Edge returns MPEG audio frames with the same format for every request.
			recovered = append(recovered, clip...)
			played++
		} else {
			log.Printf("utsei/core: Edge TTS sentence retry failed: %v", clipErr)
		}
	}
	if played == 0 {
		return nil, err
	}
	if played < len(sentences) {
		return recovered, errPartialSpeech
	}
	return recovered, nil
}

func splitSentences(text string) []string {
	var sentences []string
	start := 0
	for _, boundary := range sentenceBoundary.FindAllStringIndex(text, 3) {
		if sentence := strings.TrimSpace(text[start:boundary[1]]); sentence != "" {
			sentences = append(sentences, sentence)
		}
		start = boundary[1]
	}
	if tail := strings.TrimSpace(text[start:]); tail != "" {
		sentences = append(sentences, tail)
	}
	return sentences
}

func ttsHandler(synthesize providerSynthesizer) http.Handler {
	active := make(chan struct{}, 2)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		var payload ttsRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid speech request"})
			return
		}
		text := strings.TrimSpace(payload.Text)
		if text == "" || len(text) > 4000 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "speech text must contain 1 to 4000 bytes"})
			return
		}
		payload.Text = text

		select {
		case active <- struct{}{}:
			defer func() { <-active }()
		default:
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "speech synthesis is busy"})
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), ttsRequestTimeout)
		defer cancel()

		wantsSegments := payload.Segmented || strings.Contains(strings.ToLower(r.Header.Get("Accept")), "application/json")
		if wantsSegments {
			serveSegmentedTTS(ctx, w, payload, synthesize)
			return
		}

		audio, err := synthesize(ctx, payload)
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			return
		case errors.Is(err, errPartialSpeech) && len(audio.Data) > 0:
			w.Header().Set("X-Utsei-TTS-Partial", "true")
		case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
			log.Printf("utsei/core: TTS timed out: %v", err)
			writeJSON(w, http.StatusGatewayTimeout, map[string]string{"error": "speech synthesis timed out"})
			return
		case errors.Is(err, errKokoroConfig):
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": errKokoroConfig.Error()})
			return
		case errors.Is(err, errKokoroUnavailable):
			log.Printf("utsei/core: Kokoro TTS unavailable: %v", err)
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Kokoro TTS server is unreachable"})
			return
		case errors.Is(err, exec.ErrNotFound):
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "edge-tts is not installed on Core"})
			return
		case err != nil || len(audio.Data) == 0:
			log.Printf("utsei/core: TTS failed: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "speech synthesis failed"})
			return
		}
		contentType := audio.ContentType
		if contentType == "" {
			contentType = "audio/mpeg"
		}
		if audio.Provider != "" {
			w.Header().Set("X-Utsei-TTS-Provider", audio.Provider)
		}
		if audio.Emotion != "" {
			w.Header().Set("X-Utsei-TTS-Emotion", audio.Emotion)
		}
		if audio.PitchSemitones != 0 {
			w.Header().Set("X-Utsei-TTS-Pitch-Semitones", strconv.FormatFloat(audio.PitchSemitones, 'f', 2, 64))
		}
		if audio.VolumeDB != 0 {
			w.Header().Set("X-Utsei-TTS-Volume-DB", strconv.FormatFloat(audio.VolumeDB, 'f', 2, 64))
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(audio.Data)
	})
}

type ttsSegmentResponse struct {
	Intensity      *float64 `json:"intensity,omitempty"`
	Text           string   `json:"text"`
	Emotion        string   `json:"emotion,omitempty"`
	ContentType    string   `json:"content_type"`
	PitchSemitones float64  `json:"pitch_semitones,omitempty"`
	VolumeDB       float64  `json:"volume_db,omitempty"`
	AudioBase64    string   `json:"audio_base64"`
}

type ttsSegmentedResponse struct {
	Provider string               `json:"provider,omitempty"`
	Segments []ttsSegmentResponse `json:"segments"`
	Partial  bool                 `json:"partial,omitempty"`
}

func serveSegmentedTTS(ctx context.Context, w http.ResponseWriter, payload ttsRequest, synthesize providerSynthesizer) {
	segReqs := buildSegmentRequests(payload, maxTTSSegments)
	if len(segReqs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "speech requires spoken text"})
		return
	}
	resp := ttsSegmentedResponse{
		Segments: make([]ttsSegmentResponse, 0, len(segReqs)),
	}
	var lastErr error
	totalBytes := 0
	for _, segReq := range segReqs {
		if ctx.Err() != nil {
			if len(resp.Segments) == 0 {
				return
			}
			resp.Partial = true
			break
		}
		segCtx, cancel := context.WithTimeout(ctx, sentenceTimeout)
		audio, err := synthesize(segCtx, segReq)
		cancel()
		if err != nil && !errors.Is(err, errPartialSpeech) {
			lastErr = err
			resp.Partial = true
			log.Printf("utsei/core: TTS segment failed (%q): %v", segReq.Text, err)
			continue
		}
		if len(audio.Data) == 0 {
			resp.Partial = true
			continue
		}
		if totalBytes+len(audio.Data) > maxTTSAudioBytes {
			resp.Partial = true
			break
		}
		totalBytes += len(audio.Data)
		if resp.Provider == "" && audio.Provider != "" {
			resp.Provider = audio.Provider
		}
		contentType := audio.ContentType
		if contentType == "" {
			contentType = "audio/mpeg"
		}
		if errors.Is(err, errPartialSpeech) {
			resp.Partial = true
		}
		resp.Segments = append(resp.Segments, ttsSegmentResponse{
			Text:           segReq.Text,
			Intensity:      segReq.Intensity,
			Emotion:        audio.Emotion,
			ContentType:    contentType,
			PitchSemitones: audio.PitchSemitones,
			VolumeDB:       audio.VolumeDB,
			AudioBase64:    base64.StdEncoding.EncodeToString(audio.Data),
		})
	}
	if len(resp.Segments) == 0 {
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			return
		case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(lastErr, context.DeadlineExceeded):
			writeJSON(w, http.StatusGatewayTimeout, map[string]string{"error": "speech synthesis timed out"})
		case errors.Is(lastErr, errKokoroConfig):
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": errKokoroConfig.Error()})
		case errors.Is(lastErr, errKokoroUnavailable):
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Kokoro TTS server is unreachable"})
		case errors.Is(lastErr, exec.ErrNotFound):
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "edge-tts is not installed on Core"})
		default:
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "speech synthesis failed"})
		}
		return
	}
	if resp.Provider != "" {
		w.Header().Set("X-Utsei-TTS-Provider", resp.Provider)
	}
	if resp.Partial {
		w.Header().Set("X-Utsei-TTS-Partial", "true")
	}
	writeJSON(w, http.StatusOK, resp)
}
