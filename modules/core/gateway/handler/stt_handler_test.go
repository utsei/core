package handler

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSTTHandler_WhisperServerMultipart(t *testing.T) {
	var gotFilename, gotLang, gotPrompt, gotFormat string
	var gotAudio []byte

	whisperServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/inference" {
			t.Errorf("unexpected path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			t.Errorf("FormFile: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		gotFilename = hdr.Filename
		gotAudio, _ = io.ReadAll(file)
		gotLang = r.FormValue("language")
		gotPrompt = r.FormValue("prompt")
		gotFormat = r.FormValue("response_format")

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"text":     "  Halo\n dunia!  ",
			"language": "id",
			"duration": 1.75,
		})
	}))
	defer whisperServer.Close()

	h := NewSTTHandlerWithConfig(STTConfig{
		Provider:         "auto",
		WhisperServerURL: whisperServer.URL,
		WhisperLang:      "auto",
	})

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "voice.wav")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("RIFFfakewav"))
	_ = mw.WriteField("language", "id")
	_ = mw.WriteField("prompt", "Utsei companion")
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/stt", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var res sttResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if res.Text != "Halo dunia!" {
		t.Fatalf("expected trimmed text 'Halo dunia!', got %q", res.Text)
	}
	if res.Language != "id" || res.Provider != "whisper-server" || res.Duration != 1.75 {
		t.Fatalf("unexpected response metadata: %+v", res)
	}
	if gotFilename != "voice.wav" || string(gotAudio) != "RIFFfakewav" {
		t.Fatalf("unexpected uploaded file: name=%q audio=%q", gotFilename, string(gotAudio))
	}
	if gotLang != "id" || gotPrompt != "Utsei companion" || gotFormat != "verbose_json" {
		t.Fatalf("unexpected forwarded form fields: lang=%q prompt=%q format=%q", gotLang, gotPrompt, gotFormat)
	}
}

func TestSTTHandler_RawAudioBody(t *testing.T) {
	var gotFilename, gotLang string

	whisperServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		_, hdr, err := r.FormFile("file")
		if err == nil && hdr != nil {
			gotFilename = hdr.Filename
		}
		gotLang = r.FormValue("language")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"text":     "Hello there",
			"language": "en",
		})
	}))
	defer whisperServer.Close()

	h := NewSTTHandlerWithConfig(STTConfig{
		WhisperServerURL: whisperServer.URL,
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/stt?language=en", bytes.NewReader([]byte("OggSfake")))
	req.Header.Set("Content-Type", "audio/ogg")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotFilename != "audio.ogg" || gotLang != "en" {
		t.Fatalf("expected audio.ogg / en, got %q / %q", gotFilename, gotLang)
	}
}

func TestSTTHandler_Errors(t *testing.T) {
	hUnconfigured := NewSTTHandlerWithConfig(STTConfig{})

	// Empty body -> 400
	req := httptest.NewRequest(http.MethodPost, "/api/v1/stt", nil)
	rec := httptest.NewRecorder()
	hUnconfigured.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty audio, got %d", rec.Code)
	}

	// Non-empty body with no provider configured -> 503
	req = httptest.NewRequest(http.MethodPost, "/api/v1/stt", strings.NewReader("RIFFwav"))
	rec = httptest.NewRecorder()
	hUnconfigured.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when unconfigured, got %d: %s", rec.Code, rec.Body.String())
	}

	// Unreachable whisper-server -> 503
	closedServer := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closedServer.URL
	closedServer.Close()

	hUnreachable := NewSTTHandlerWithConfig(STTConfig{WhisperServerURL: closedURL})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/stt", strings.NewReader("RIFFwav"))
	rec = httptest.NewRecorder()
	hUnreachable.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for unreachable whisper-server, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSTTHandler_CLIFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture is POSIX-only")
	}

	tmpDir := t.TempDir()
	fakeBin := filepath.Join(tmpDir, "fake-whisper-cli")
	script := `#!/bin/sh
out=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --output-file) out="$2"; shift 2 ;;
    *) shift ;;
  esac
done
printf "  Transcribed by CLI  \n" > "${out}.txt"
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	closedServer := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closedServer.URL
	closedServer.Close()

	h := NewSTTHandlerWithConfig(STTConfig{
		Provider:         "auto",
		WhisperServerURL: closedURL,
		WhisperBin:       fakeBin,
		WhisperModel:     filepath.Join(tmpDir, "ggml-small.bin"),
		WhisperLang:      "id",
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/stt", strings.NewReader("RIFFwav"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 via CLI fallback, got %d: %s", rec.Code, rec.Body.String())
	}
	var res sttResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if res.Text != "Transcribed by CLI" || res.Provider != "whisper-cli" || res.Language != "id" {
		t.Fatalf("unexpected CLI fallback result: %+v", res)
	}
}
