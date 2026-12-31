package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const (
	defaultTTSVoice    = "en-GB-SoniaNeural"
	ttsRequestTimeout  = 45 * time.Second
	fullAttemptTimeout = 25 * time.Second
	sentenceTimeout    = 20 * time.Second
)

var (
	errEdgeUnavailable = errors.New("Edge TTS did not finish sending audio")
	errPartialSpeech   = errors.New("Edge TTS skipped some sentences")
	sentenceBoundary   = regexp.MustCompile(`[.!?]+["'”’)]*(?:[ \t]+|$)|\n+`)
)

type speechSynthesizer func(context.Context, string) ([]byte, error)

func NewTTSHandler(binary, voice string) http.Handler {
	if strings.TrimSpace(voice) == "" {
		voice = defaultTTSVoice
	}
	generate := func(ctx context.Context, text string) ([]byte, error) {
		audio, err := exec.CommandContext(ctx, binary, "--no-progress", "--voice", voice, "--text="+text, "--write-media", "-").Output()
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
	return ttsHandler(func(ctx context.Context, text string) ([]byte, error) {
		return synthesizeSpeech(ctx, text, generate)
	})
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

func ttsHandler(synthesize speechSynthesizer) http.Handler {
	active := make(chan struct{}, 2)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		var payload struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid speech request"})
			return
		}
		text := strings.TrimSpace(payload.Text)
		if text == "" || len(text) > 4000 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "speech text must contain 1 to 4000 bytes"})
			return
		}

		select {
		case active <- struct{}{}:
			defer func() { <-active }()
		default:
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "speech synthesis is busy"})
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), ttsRequestTimeout)
		defer cancel()
		audio, err := synthesize(ctx, text)
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			return
		case errors.Is(err, errPartialSpeech) && len(audio) > 0:
			w.Header().Set("X-Utsei-TTS-Partial", "true")
		case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
			log.Printf("utsei/core: Edge TTS timed out: %v", err)
			writeJSON(w, http.StatusGatewayTimeout, map[string]string{"error": "speech synthesis timed out"})
			return
		case errors.Is(err, exec.ErrNotFound):
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "edge-tts is not installed on Core"})
			return
		case err != nil || len(audio) == 0:
			log.Printf("utsei/core: Edge TTS failed: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Edge TTS could not synthesize speech"})
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(audio)
	})
}
