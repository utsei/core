package handler

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSTTHandler_SherpaMultipart(t *testing.T) {
	var gotFilename, gotLang string
	var gotAudio []byte

	sherpaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"text":     "  Hello\n world!  ",
			"language": "en",
			"duration": 1.75,
			"model":    "sherpa-onnx-zipformer-en-2023-06-26",
		})
	}))
	defer sherpaServer.Close()

	h := NewSTTHandlerWithConfig(STTConfig{
		Provider:        "sherpa",
		SherpaServerURL: sherpaServer.URL,
		Language:        "en",
	})

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "voice.wav")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("RIFFfakewav"))
	_ = mw.WriteField("language", "en")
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
	if res.Text != "Hello world!" {
		t.Fatalf("expected trimmed text 'Hello world!', got %q", res.Text)
	}
	if res.Language != "en" || res.Provider != "sherpa-onnx" || res.Duration != 1.75 || res.Model != "sherpa-onnx-zipformer-en-2023-06-26" {
		t.Fatalf("unexpected response metadata: %+v", res)
	}
	if gotFilename != "voice.wav" || string(gotAudio) != "RIFFfakewav" || gotLang != "en" {
		t.Fatalf("unexpected forwarded request: name=%q audio=%q lang=%q", gotFilename, string(gotAudio), gotLang)
	}
}

func TestSTTHandler_RawAudioBody(t *testing.T) {
	var gotFilename, gotLang string

	sherpaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	defer sherpaServer.Close()

	h := NewSTTHandlerWithConfig(STTConfig{
		SherpaServerURL: sherpaServer.URL,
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

	// Non-empty body with no SHERPA_SERVER_URL -> 503
	req = httptest.NewRequest(http.MethodPost, "/api/v1/stt", strings.NewReader("RIFFwav"))
	rec = httptest.NewRecorder()
	hUnconfigured.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when unconfigured, got %d: %s", rec.Code, rec.Body.String())
	}

	// Unsupported provider -> 503
	hUnsupported := NewSTTHandlerWithConfig(STTConfig{Provider: "unknown", SherpaServerURL: "http://127.0.0.1:8178"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/stt", strings.NewReader("RIFFwav"))
	rec = httptest.NewRecorder()
	hUnsupported.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for unsupported provider, got %d: %s", rec.Code, rec.Body.String())
	}

	// Unreachable sherpa server -> 503
	closedServer := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closedServer.URL
	closedServer.Close()

	hUnreachable := NewSTTHandlerWithConfig(STTConfig{SherpaServerURL: closedURL})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/stt", strings.NewReader("RIFFwav"))
	rec = httptest.NewRecorder()
	hUnreachable.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for unreachable sherpa server, got %d: %s", rec.Code, rec.Body.String())
	}
}
