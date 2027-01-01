package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	sttRequestTimeout = 60 * time.Second
	maxSTTAudioBytes  = 25 << 20
	defaultSTTLang    = "auto"
)

var (
	errWhisperConfig      = errors.New("WHISPER_SERVER_URL or WHISPER_BIN+WHISPER_MODEL is required for /api/v1/stt")
	errWhisperUnavailable = errors.New("whisper.cpp server is unreachable")
	errSTTAudioTooLarge   = errors.New("audio payload exceeds maximum size")
)

// STTConfig configures speech-to-text providers for /api/v1/stt.
type STTConfig struct {
	Provider         string
	WhisperServerURL string
	WhisperBin       string
	WhisperModel     string
	WhisperLang      string
	WhisperPrompt    string
	HTTPClient       *http.Client
}

type sttRequest struct {
	Audio    []byte
	Filename string
	Language string
	Prompt   string
}

type sttResult struct {
	Text     string  `json:"text"`
	Language string  `json:"language,omitempty"`
	Duration float64 `json:"duration,omitempty"`
	Provider string  `json:"provider"`
}

type speechTranscriber func(context.Context, sttRequest) (sttResult, error)

func NewSTTHandlerWithConfig(cfg STTConfig) http.Handler {
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if provider == "" {
		provider = "auto"
	}

	serverURL := strings.TrimSpace(cfg.WhisperServerURL)
	cliBin := strings.TrimSpace(cfg.WhisperBin)
	cliModel := strings.TrimSpace(cfg.WhisperModel)

	var serverTranscriber speechTranscriber
	if serverURL != "" {
		serverTranscriber = newWhisperServerTranscriber(cfg, serverURL)
	}

	var cliTranscriber speechTranscriber
	if cliBin != "" && cliModel != "" {
		cliTranscriber = newWhisperCLITranscriber(cfg, cliBin, cliModel)
	}

	switch provider {
	case "whisper-server":
		if serverTranscriber == nil {
			return sttHandler(unavailableTranscriber(errors.New("WHISPER_SERVER_URL is required when STT_PROVIDER=whisper-server")))
		}
		return sttHandler(serverTranscriber)
	case "whisper-cli":
		if cliTranscriber == nil {
			return sttHandler(unavailableTranscriber(errors.New("WHISPER_BIN and WHISPER_MODEL are required when STT_PROVIDER=whisper-cli")))
		}
		return sttHandler(cliTranscriber)
	case "auto", "whisper":
		if serverTranscriber != nil && cliTranscriber != nil {
			return sttHandler(func(ctx context.Context, req sttRequest) (sttResult, error) {
				res, err := serverTranscriber(ctx, req)
				if err == nil || ctx.Err() != nil || !errors.Is(err, errWhisperUnavailable) {
					return res, err
				}
				log.Printf("utsei/core: whisper-server unavailable (%v), falling back to whisper-cli", err)
				fallback, cliErr := cliTranscriber(ctx, req)
				if errors.Is(cliErr, exec.ErrNotFound) {
					return sttResult{}, err
				}
				return fallback, cliErr
			})
		}
		if serverTranscriber != nil {
			return sttHandler(serverTranscriber)
		}
		if cliTranscriber != nil {
			return sttHandler(cliTranscriber)
		}
		return sttHandler(unavailableTranscriber(errWhisperConfig))
	default:
		return sttHandler(unavailableTranscriber(fmt.Errorf("unsupported STT_PROVIDER %q", provider)))
	}
}

func unavailableTranscriber(err error) speechTranscriber {
	return func(_ context.Context, _ sttRequest) (sttResult, error) {
		return sttResult{}, err
	}
}

func sttHandler(transcribe speechTranscriber) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, status, err := parseSTTRequest(w, r)
		if err != nil {
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), sttRequestTimeout)
		defer cancel()

		res, err := transcribe(ctx, req)
		if err != nil {
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				writeJSON(w, http.StatusGatewayTimeout, map[string]string{"error": "speech transcription timed out"})
			case errors.Is(err, errWhisperConfig), errors.Is(err, errWhisperUnavailable), errors.Is(err, exec.ErrNotFound):
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			default:
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			}
			return
		}

		writeJSON(w, http.StatusOK, res)
	})
}

func parseSTTRequest(w http.ResponseWriter, r *http.Request) (sttRequest, int, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSTTAudioBytes+(1<<20))
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))

	if strings.HasPrefix(mediaType, "multipart/") {
		if err := r.ParseMultipartForm(maxSTTAudioBytes); err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				return sttRequest{}, http.StatusRequestEntityTooLarge, errSTTAudioTooLarge
			}
			return sttRequest{}, http.StatusBadRequest, fmt.Errorf("invalid multipart form: %w", err)
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}

		file, header, err := r.FormFile("file")
		if err != nil {
			file, header, err = r.FormFile("audio")
			if err != nil {
				return sttRequest{}, http.StatusBadRequest, errors.New("audio file field 'file' is required")
			}
		}
		defer file.Close()

		data, err := readBoundedAudio(file, maxSTTAudioBytes)
		if err != nil {
			if errors.Is(err, errSTTAudioTooLarge) {
				return sttRequest{}, http.StatusRequestEntityTooLarge, err
			}
			return sttRequest{}, http.StatusBadRequest, fmt.Errorf("failed to read audio file: %w", err)
		}
		if len(data) == 0 {
			return sttRequest{}, http.StatusBadRequest, errors.New("audio file is empty")
		}

		filename := "audio.wav"
		if header != nil && strings.TrimSpace(header.Filename) != "" {
			filename = filepath.Base(header.Filename)
		}
		lang := strings.TrimSpace(r.FormValue("language"))
		if lang == "" {
			lang = strings.TrimSpace(r.URL.Query().Get("language"))
		}
		prompt := strings.TrimSpace(r.FormValue("prompt"))
		if prompt == "" {
			prompt = strings.TrimSpace(r.URL.Query().Get("prompt"))
		}

		return sttRequest{
			Audio:    data,
			Filename: filename,
			Language: lang,
			Prompt:   prompt,
		}, http.StatusOK, nil
	}

	data, err := readBoundedAudio(r.Body, maxSTTAudioBytes)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.Is(err, errSTTAudioTooLarge) || errors.As(err, &maxBytesErr) {
			return sttRequest{}, http.StatusRequestEntityTooLarge, errSTTAudioTooLarge
		}
		return sttRequest{}, http.StatusBadRequest, fmt.Errorf("failed to read audio body: %w", err)
	}
	if len(data) == 0 {
		return sttRequest{}, http.StatusBadRequest, errors.New("audio body is empty")
	}

	filename := strings.TrimSpace(r.URL.Query().Get("filename"))
	if filename != "" {
		filename = filepath.Base(filename)
	} else {
		filename = filenameForContentType(mediaType)
	}

	return sttRequest{
		Audio:    data,
		Filename: filename,
		Language: strings.TrimSpace(r.URL.Query().Get("language")),
		Prompt:   strings.TrimSpace(r.URL.Query().Get("prompt")),
	}, http.StatusOK, nil
}

func readBoundedAudio(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errSTTAudioTooLarge
	}
	return data, nil
}

func filenameForContentType(mediaType string) string {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "audio/mpeg", "audio/mp3":
		return "audio.mp3"
	case "audio/ogg", "audio/opus":
		return "audio.ogg"
	case "audio/webm":
		return "audio.webm"
	case "audio/flac":
		return "audio.flac"
	case "audio/mp4", "audio/m4a", "audio/x-m4a":
		return "audio.m4a"
	default:
		return "audio.wav"
	}
}

func newWhisperServerTranscriber(cfg STTConfig, baseURL string) speechTranscriber {
	endpoint := strings.TrimRight(baseURL, "/")
	if !strings.HasSuffix(endpoint, "/inference") {
		endpoint += "/inference"
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: sttRequestTimeout}
	}
	defaultLang := strings.TrimSpace(cfg.WhisperLang)
	if defaultLang == "" {
		defaultLang = defaultSTTLang
	}
	defaultPrompt := strings.TrimSpace(cfg.WhisperPrompt)

	return func(ctx context.Context, req sttRequest) (sttResult, error) {
		lang := req.Language
		if lang == "" {
			lang = defaultLang
		}
		prompt := req.Prompt
		if prompt == "" {
			prompt = defaultPrompt
		}
		filename := req.Filename
		if filename == "" {
			filename = "audio.wav"
		}

		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, err := writer.CreateFormFile("file", filename)
		if err != nil {
			return sttResult{}, fmt.Errorf("failed to build multipart upload: %w", err)
		}
		if _, err := part.Write(req.Audio); err != nil {
			return sttResult{}, fmt.Errorf("failed to write audio upload: %w", err)
		}
		_ = writer.WriteField("response_format", "verbose_json")
		_ = writer.WriteField("temperature", "0.0")
		_ = writer.WriteField("temperature_inc", "0.2")
		_ = writer.WriteField("no_language_probabilities", "true")
		if lang != "" {
			_ = writer.WriteField("language", lang)
		}
		if prompt != "" {
			_ = writer.WriteField("prompt", prompt)
		}
		if err := writer.Close(); err != nil {
			return sttResult{}, fmt.Errorf("failed to finalize multipart upload: %w", err)
		}

		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
		if err != nil {
			return sttResult{}, fmt.Errorf("invalid WHISPER_SERVER_URL: %w", err)
		}
		httpReq.Header.Set("Content-Type", writer.FormDataContentType())

		resp, err := client.Do(httpReq)
		if err != nil {
			if ctx.Err() != nil {
				return sttResult{}, ctx.Err()
			}
			return sttResult{}, fmt.Errorf("%w: %v", errWhisperUnavailable, err)
		}
		defer resp.Body.Close()

		respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return sttResult{}, fmt.Errorf("failed to read whisper-server response: %w", err)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			detail := strings.TrimSpace(string(respBytes))
			if detail == "" {
				detail = resp.Status
			}
			return sttResult{}, fmt.Errorf("whisper-server returned %d: %s", resp.StatusCode, detail)
		}

		var parsed struct {
			Text     string  `json:"text"`
			Language string  `json:"language"`
			Duration float64 `json:"duration"`
			Error    string  `json:"error"`
		}
		if err := json.Unmarshal(respBytes, &parsed); err != nil {
			return sttResult{}, fmt.Errorf("invalid whisper-server JSON response: %w", err)
		}
		if parsed.Error != "" {
			return sttResult{}, fmt.Errorf("whisper-server error: %s", parsed.Error)
		}

		detectedLang := strings.TrimSpace(parsed.Language)
		if detectedLang == "" && lang != "auto" {
			detectedLang = lang
		}

		return sttResult{
			Text:     cleanTranscript(parsed.Text),
			Language: detectedLang,
			Duration: parsed.Duration,
			Provider: "whisper-server",
		}, nil
	}
}

func cleanTranscript(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func newWhisperCLITranscriber(cfg STTConfig, binary, modelPath string) speechTranscriber {
	defaultLang := strings.TrimSpace(cfg.WhisperLang)
	if defaultLang == "" {
		defaultLang = defaultSTTLang
	}
	defaultPrompt := strings.TrimSpace(cfg.WhisperPrompt)

	return func(ctx context.Context, req sttRequest) (sttResult, error) {
		tmpDir, err := os.MkdirTemp("", "utsei-stt-*")
		if err != nil {
			return sttResult{}, fmt.Errorf("failed to create temp dir: %w", err)
		}
		defer os.RemoveAll(tmpDir)

		ext := strings.ToLower(filepath.Ext(req.Filename))
		if ext == "" || len(ext) > 8 {
			ext = ".wav"
		}
		audioPath := filepath.Join(tmpDir, "input"+ext)
		if err := os.WriteFile(audioPath, req.Audio, 0o600); err != nil {
			return sttResult{}, fmt.Errorf("failed to write temp audio file: %w", err)
		}

		outPrefix := filepath.Join(tmpDir, "transcript")
		lang := req.Language
		if lang == "" {
			lang = defaultLang
		}
		prompt := req.Prompt
		if prompt == "" {
			prompt = defaultPrompt
		}

		args := []string{
			"-m", modelPath,
			"-f", audioPath,
			"-l", lang,
			"-nt",
			"--output-txt",
			"--output-file", outPrefix,
		}
		if prompt != "" {
			args = append(args, "--prompt", prompt)
		}

		cmd := exec.CommandContext(ctx, binary, args...)
		output, err := cmd.CombinedOutput()
		if ctx.Err() != nil {
			return sttResult{}, ctx.Err()
		}
		if err != nil {
			if errors.Is(err, exec.ErrNotFound) {
				return sttResult{}, err
			}
			detail := lastStderrLine(output)
			if detail == "" {
				detail = err.Error()
			}
			return sttResult{}, fmt.Errorf("whisper-cli failed: %s", detail)
		}

		txtBytes, err := os.ReadFile(outPrefix + ".txt")
		if err != nil {
			return sttResult{}, fmt.Errorf("whisper-cli did not produce transcript: %w", err)
		}

		resLang := lang
		if resLang == "auto" {
			resLang = ""
		}

		return sttResult{
			Text:     cleanTranscript(string(txtBytes)),
			Language: resLang,
			Provider: "whisper-cli",
		}, nil
	}
}
