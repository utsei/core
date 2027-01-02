package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultSTTProvider = "sherpa"
	defaultSTTTimeout  = 60 * time.Second
	maxSTTAudioBytes   = 25 << 20 // 25 MB
)

var (
	errSTTNotConfigured = errors.New("STT provider is not configured")
	errSTTUnavailable   = errors.New("STT provider is unavailable")
)

// STTConfig configures the POST /api/v1/stt handler.
type STTConfig struct {
	Provider        string
	SherpaServerURL string
	Language        string
	Timeout         time.Duration
}

type sttResult struct {
	Text     string  `json:"text"`
	Language string  `json:"language,omitempty"`
	Duration float64 `json:"duration,omitempty"`
	Provider string  `json:"provider"`
	Model    string  `json:"model,omitempty"`
}

func NewSTTHandlerWithConfig(cfg STTConfig) http.Handler {
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if provider == "" {
		provider = defaultSTTProvider
	}
	serverURL := strings.TrimRight(strings.TrimSpace(cfg.SherpaServerURL), "/")
	defaultLang := strings.TrimSpace(cfg.Language)
	if defaultLang == "" {
		defaultLang = "en"
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultSTTTimeout
	}
	httpClient := &http.Client{Timeout: timeout}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		audio, filename, lang, err := readSTTUpload(w, r, defaultLang)
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "audio payload exceeds maximum size"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}

		if provider != "sherpa" && provider != "sherpa-onnx" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{
				"error": fmt.Sprintf("unsupported STT provider %q (supported: sherpa)", provider),
			})
			return
		}
		if serverURL == "" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{
				"error": "Sherpa-ONNX STT is not configured (set SHERPA_SERVER_URL)",
			})
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()

		res, err := transcribeWithSherpa(ctx, httpClient, serverURL, audio, filename, lang)
		if err != nil {
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				writeJSON(w, http.StatusGatewayTimeout, map[string]string{"error": "STT transcription timed out"})
			case errors.Is(err, errSTTNotConfigured), errors.Is(err, errSTTUnavailable):
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			default:
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			}
			return
		}

		writeJSON(w, http.StatusOK, res)
	})
}

func readSTTUpload(w http.ResponseWriter, r *http.Request, defaultLang string) ([]byte, string, string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSTTAudioBytes)
	contentType := r.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(contentType)

	lang := strings.TrimSpace(r.URL.Query().Get("language"))
	if lang == "" {
		lang = defaultLang
	}

	if mediaType == "multipart/form-data" {
		if err := r.ParseMultipartForm(maxSTTAudioBytes); err != nil {
			return nil, "", "", fmt.Errorf("invalid multipart form: %w", err)
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			return nil, "", "", errors.New("multipart field 'file' is required")
		}
		defer file.Close()

		data, err := io.ReadAll(file)
		if err != nil {
			return nil, "", "", fmt.Errorf("failed to read uploaded audio: %w", err)
		}
		if len(data) == 0 {
			return nil, "", "", errors.New("audio file is empty")
		}
		if formLang := strings.TrimSpace(r.FormValue("language")); formLang != "" {
			lang = formLang
		}
		name := filepath.Base(strings.TrimSpace(hdr.Filename))
		if name == "" || name == "." || name == "/" {
			name = "audio.wav"
		}
		return data, name, lang, nil
	}

	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, "", "", fmt.Errorf("failed to read audio body: %w", err)
	}
	if len(data) == 0 {
		return nil, "", "", errors.New("audio body is required")
	}
	return data, filenameForAudioMediaType(mediaType), lang, nil
}

func filenameForAudioMediaType(mediaType string) string {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "audio/ogg", "application/ogg":
		return "audio.ogg"
	case "audio/mpeg", "audio/mp3":
		return "audio.mp3"
	case "audio/webm":
		return "audio.webm"
	case "audio/mp4", "audio/m4a", "audio/x-m4a":
		return "audio.m4a"
	case "audio/flac":
		return "audio.flac"
	default:
		return "audio.wav"
	}
}

func transcribeWithSherpa(ctx context.Context, client *http.Client, serverURL string, audio []byte, filename, lang string) (sttResult, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return sttResult{}, fmt.Errorf("encode multipart audio: %w", err)
	}
	// Store only the multipart envelope. Sherpa requires a known Content-Length.
	headerLen := body.Len()
	if lang != "" {
		_ = mw.WriteField("language", lang)
	}
	if err := mw.Close(); err != nil {
		return sttResult{}, fmt.Errorf("finalize multipart audio: %w", err)
	}

	envelope := body.Bytes()
	payload := io.MultiReader(bytes.NewReader(envelope[:headerLen]), bytes.NewReader(audio), bytes.NewReader(envelope[headerLen:]))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL+"/inference", payload)
	if err != nil {
		return sttResult{}, fmt.Errorf("build sherpa request: %w", err)
	}
	req.ContentLength = int64(len(envelope) + len(audio))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return sttResult{}, context.DeadlineExceeded
		}
		return sttResult{}, fmt.Errorf("%w: sherpa server request failed: %v", errSTTUnavailable, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return sttResult{}, fmt.Errorf("read sherpa response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return sttResult{}, fmt.Errorf("sherpa server returned %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var parsed struct {
		Text     string  `json:"text"`
		Language string  `json:"language"`
		Duration float64 `json:"duration"`
		Model    string  `json:"model"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return sttResult{}, fmt.Errorf("decode sherpa response: %w", err)
	}

	resLang := strings.TrimSpace(parsed.Language)
	if resLang == "" {
		resLang = lang
	}
	return sttResult{
		Text:     strings.Join(strings.Fields(parsed.Text), " "),
		Language: resLang,
		Duration: parsed.Duration,
		Provider: "sherpa-onnx",
		Model:    strings.TrimSpace(parsed.Model),
	}, nil
}
