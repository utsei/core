package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestTTSHandler(t *testing.T) {
	for _, tc := range []struct {
		name    string
		text    string
		mp3     string
		err     error
		status  int
		invoked bool
	}{
		{name: "speech", text: " Hello, Emily! ", mp3: "mp3 data", status: http.StatusOK, invoked: true},
		{name: "missing CLI", text: "Hello, Emily!", err: exec.ErrNotFound, status: http.StatusServiceUnavailable, invoked: true},
		{name: "blank", text: " ", status: http.StatusBadRequest},
		{name: "too long", text: strings.Repeat("a", 4001), status: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invoked := false
			handler := ttsHandler(func(_ context.Context, text string) ([]byte, error) {
				invoked = true
				if text != strings.TrimSpace(tc.text) {
					t.Fatalf("synthesized text = %q", text)
				}
				return []byte(tc.mp3), tc.err
			})
			request := httptest.NewRequest(http.MethodPost, "/api/v1/tts", strings.NewReader(`{"text":"`+tc.text+`"}`))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tc.status || invoked != tc.invoked {
				t.Fatalf("status = %d, synthesis called = %t", response.Code, invoked)
			}
			if tc.status == http.StatusOK && (response.Header().Get("Content-Type") != "audio/mpeg" || response.Body.String() != tc.mp3) {
				t.Fatal("response did not contain the synthesized MP3")
			}
		})
	}
}

func TestSynthesizeSpeechRecoversSentences(t *testing.T) {
	const text = "Good morning. See you soon! Goodbye."
	audio, err := synthesizeSpeech(context.Background(), text, func(_ context.Context, sentence string) ([]byte, error) {
		switch sentence {
		case text, "See you soon!":
			return nil, errEdgeUnavailable
		case "Good morning.":
			return []byte("first"), nil
		case "Goodbye.":
			return []byte("third"), nil
		default:
			t.Fatalf("unexpected sentence: %q", sentence)
			return nil, nil
		}
	})
	if err != errPartialSpeech || string(audio) != "firstthird" {
		t.Fatalf("got audio %q and error %v", audio, err)
	}
}

func TestLastStderrLine(t *testing.T) {
	stderr := []byte("Traceback (most recent call last):\n  ...\nedge_tts.exceptions.ConnectionClosedBeforeAudio: closed\n\n")
	if got := lastStderrLine(stderr); got != "edge_tts.exceptions.ConnectionClosedBeforeAudio: closed" {
		t.Fatalf("got %q", got)
	}
	if got := lastStderrLine([]byte("  \n\t\n")); got != "" {
		t.Fatalf("expected empty string, got %q", got)
	}
}
