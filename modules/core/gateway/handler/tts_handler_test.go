package handler

import (
	"context"
	"encoding/binary"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"google.golang.org/grpc"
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
			handler := ttsHandler(func(_ context.Context, text string) (speechAudio, error) {
				invoked = true
				if text != strings.TrimSpace(tc.text) {
					t.Fatalf("synthesized text = %q", text)
				}
				return speechAudio{Data: []byte(tc.mp3), ContentType: "audio/mpeg"}, tc.err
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

func TestKokoroGRPCSynthesizer(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer lis.Close()

	var gotReq kokoroSynthesizeRequest
	srv := grpc.NewServer(grpc.ForceServerCodec(kokoroServerTestCodec{}))
	srv.RegisterService(&grpc.ServiceDesc{
		ServiceName: "tts.TTSService",
		HandlerType: (*any)(nil),
		Methods: []grpc.MethodDesc{
			{
				MethodName: "Synthesize",
				Handler: func(_ any, ctx context.Context, dec func(any) error, _ grpc.UnaryServerInterceptor) (any, error) {
					if err := dec(&gotReq); err != nil {
						return nil, err
					}
					pcm := make([]byte, 12)
					binary.LittleEndian.PutUint32(pcm[0:4], math.Float32bits(0.5))
					binary.LittleEndian.PutUint32(pcm[4:8], math.Float32bits(-1.5)) // clamped to -1.0
					binary.LittleEndian.PutUint32(pcm[8:12], math.Float32bits(float32(math.NaN())))
					return &kokoroSynthesizeResponse{
						AudioPCM:   pcm,
						SampleRate: 24000,
					}, nil
				},
			},
		},
	}, new(any))
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	handler := NewTTSHandlerWithConfig(TTSConfig{
		Provider:       "kokoro",
		KokoroGRPCAddr: lis.Addr().String(),
		KokoroVoice:    "bf_emma",
		KokoroSpeed:    1.1,
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tts", strings.NewReader(`{"text":"Hello from go-kokoro-tts."}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "audio/wav" {
		t.Fatalf("Content-Type = %q, want audio/wav", rec.Header().Get("Content-Type"))
	}
	if gotReq.Text != "Hello from go-kokoro-tts." || gotReq.VoiceName != "bf_emma" || gotReq.LangCode != "en-gb" {
		t.Fatalf("unexpected gRPC request: %+v", gotReq)
	}
	if math.Abs(float64(gotReq.Speed)-1.1) > 1e-5 {
		t.Fatalf("speed = %v, want 1.1", gotReq.Speed)
	}
	wav := rec.Body.Bytes()
	if len(wav) != 44+6 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		t.Fatalf("unexpected WAV length/header: len=%d", len(wav))
	}
	if rate := binary.LittleEndian.Uint32(wav[24:28]); rate != 24000 {
		t.Fatalf("sample rate = %d, want 24000", rate)
	}
	s0 := int16(binary.LittleEndian.Uint16(wav[44:46]))
	s1 := int16(binary.LittleEndian.Uint16(wav[46:48]))
	s2 := int16(binary.LittleEndian.Uint16(wav[48:50]))
	if s0 != 16384 || s1 != -32767 || s2 != 0 {
		t.Fatalf("unexpected PCM samples: %d, %d, %d", s0, s1, s2)
	}
}

type kokoroServerTestCodec struct{}

func (kokoroServerTestCodec) Name() string { return "proto" }

func (kokoroServerTestCodec) Marshal(v any) ([]byte, error) {
	resp := v.(*kokoroSynthesizeResponse)
	var b []byte
	// Tag 1 bytes (audio_pcm)
	b = append(b, 0x0a)
	b = binary.AppendUvarint(b, uint64(len(resp.AudioPCM)))
	b = append(b, resp.AudioPCM...)
	// Tag 2 varint (sample_rate)
	b = append(b, 0x10)
	b = binary.AppendUvarint(b, uint64(resp.SampleRate))
	return b, nil
}

func (kokoroServerTestCodec) Unmarshal(data []byte, v any) error {
	req := v.(*kokoroSynthesizeRequest)
	for len(data) > 0 {
		tag, n := binary.Uvarint(data)
		data = data[n:]
		fieldNum := tag >> 3
		wireType := tag & 0x07
		if wireType == 2 {
			l, ln := binary.Uvarint(data)
			data = data[ln:]
			s := string(data[:l])
			data = data[l:]
			switch fieldNum {
			case 1:
				req.Text = s
			case 2:
				req.VoiceName = s
			case 3:
				req.LangCode = s
			}
		} else if wireType == 5 {
			req.Speed = math.Float32frombits(binary.LittleEndian.Uint32(data[:4]))
			data = data[4:]
		}
	}
	return nil
}

func TestInferKokoroLang(t *testing.T) {
	for _, tc := range []struct {
		voice string
		want  string
	}{
		{voice: "bf_emma", want: "en-gb"},
		{voice: "bm_george", want: "en-gb"},
		{voice: "af_heart", want: "en-us"},
		{voice: "af_sarah:60,am_adam:40", want: "en-us"},
	} {
		if got := inferKokoroLang(tc.voice); got != tc.want {
			t.Fatalf("inferKokoroLang(%q) = %q, want %q", tc.voice, got, tc.want)
		}
	}
}

func TestKokoroMissingConfigReturnsUnavailable(t *testing.T) {
	handler := NewTTSHandlerWithConfig(TTSConfig{Provider: "kokoro"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tts", strings.NewReader(`{"text":"Hi"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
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
