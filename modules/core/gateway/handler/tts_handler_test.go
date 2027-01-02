package handler

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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
			handler := ttsHandler(func(_ context.Context, req ttsRequest) (speechAudio, error) {
				invoked = true
				if req.Text != strings.TrimSpace(tc.text) {
					t.Fatalf("synthesized text = %q", req.Text)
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
		Provider:       "edge",
		KokoroGRPCAddr: lis.Addr().String(),
		KokoroVoice:    "bf_emma",
		KokoroSpeed:    1.1,
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tts", strings.NewReader(`{"text":"Hello from go-kokoro-tts.","kokoro_only":true}`))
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

func TestKokoroOnlySkipsEdgeFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Edge stub requires a POSIX shell")
	}
	edge := filepath.Join(t.TempDir(), "edge-tts")
	if err := os.WriteFile(edge, []byte("#!/bin/sh\nprintf 'edge audio'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(grpc.UnknownServiceHandler(func(any, grpc.ServerStream) error {
		return status.Error(codes.Unavailable, "test Kokoro outage")
	}))
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	for _, addr := range []string{"", listener.Addr().String()} {
		handler := NewTTSHandlerWithConfig(TTSConfig{
			Provider:       "auto",
			KokoroGRPCAddr: addr,
			EdgeTTSBinary:  edge,
		})
		for _, tc := range []struct {
			body   string
			status int
		}{
			{`{"text":"Hello."}`, http.StatusOK},
			{`{"text":"Hello.","kokoro_only":true}`, http.StatusServiceUnavailable},
			{`{"text":"Hello. Goodbye.","kokoro_only":true,"segmented":true}`, http.StatusServiceUnavailable},
		} {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/tts", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("Kokoro address %q, request %s: status %d, want %d (%s)", addr, tc.body, rec.Code, tc.status, rec.Body.String())
			}
			if tc.status == http.StatusOK && rec.Header().Get("X-Utsei-TTS-Provider") != "edge" {
				t.Fatalf("default request did not use the Edge fallback: %s", rec.Body.String())
			}
		}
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

func TestResolveTTSParams(t *testing.T) {
	half := 0.5
	zero := 0.0
	customSpeed := 1.35
	customPitch := -2.0
	customVolume := -4.0

	sad := resolveTTSParams(ttsRequest{Text: "Sorry", Emotion: "sad"}, "bf_emma", "en-gb", 1.0)
	if math.Abs(sad.Speed-0.88) > 1e-6 || math.Abs(sad.PitchSemitones-(-0.6)) > 1e-6 || math.Abs(sad.VolumeDB-(-2.0)) > 1e-6 {
		t.Fatalf("unexpected sad preset: %+v", sad)
	}

	sadHalf := resolveTTSParams(ttsRequest{Text: "Sorry", Emotion: "sad", Intensity: &half}, "bf_emma", "en-gb", 1.0)
	if math.Abs(sadHalf.Speed-0.94) > 1e-6 || math.Abs(sadHalf.PitchSemitones-(-0.3)) > 1e-6 || math.Abs(sadHalf.VolumeDB-(-1.0)) > 1e-6 {
		t.Fatalf("unexpected half-intensity sad preset: %+v", sadHalf)
	}

	sadZero := resolveTTSParams(ttsRequest{Text: "Sorry", Emotion: "sad", Intensity: &zero}, "bf_emma", "en-gb", 1.0)
	if sadZero.Speed != 1.0 || sadZero.PitchSemitones != 0 || sadZero.VolumeDB != 0 {
		t.Fatalf("expected neutral at zero intensity, got %+v", sadZero)
	}

	override := resolveTTSParams(ttsRequest{
		Text:    "Hello",
		Emotion: "happy",
		Voice:   "af_sarah:60,am_adam:40",
		Speed:   &customSpeed,
		Pitch:   &customPitch,
		Volume:  &customVolume,
	}, "bf_emma", "en-gb", 1.0)
	if override.Voice != "af_sarah:60,am_adam:40" || override.Lang != "" {
		t.Fatalf("expected overridden voice with cleared lang, got %+v", override)
	}
	if override.Speed != customSpeed || override.PitchSemitones != customPitch || override.VolumeDB != customVolume {
		t.Fatalf("unexpected overridden values: %+v", override)
	}

	unknown := resolveTTSParams(ttsRequest{Text: "Blink", Emotion: "blink"}, "bf_emma", "en-gb", 1.05)
	if unknown.Speed != 1.05 || unknown.PitchSemitones != 0 || unknown.VolumeDB != 0 {
		t.Fatalf("expected base neutral params for blink, got %+v", unknown)
	}
}

func TestBuildEdgeTTSArgs(t *testing.T) {
	neutral := buildEdgeTTSArgs(ttsParams{Voice: "en-GB-SoniaNeural", Speed: 1.0})
	if strings.Join(neutral, " ") != "--no-progress --voice en-GB-SoniaNeural" {
		t.Fatalf("unexpected neutral args: %v", neutral)
	}

	sad := buildEdgeTTSArgs(resolveTTSParams(ttsRequest{Text: "Oh no", Emotion: "sad"}, "en-GB-SoniaNeural", "", 1.0))
	want := "--no-progress --voice en-GB-SoniaNeural --rate=-12% --pitch=-4Hz --volume=-21%"
	if strings.Join(sad, " ") != want {
		t.Fatalf("got %q, want %q", strings.Join(sad, " "), want)
	}
}

func TestKokoroEmotionAndOverrides(t *testing.T) {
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
				Handler: func(_ any, _ context.Context, dec func(any) error, _ grpc.UnaryServerInterceptor) (any, error) {
					if err := dec(&gotReq); err != nil {
						return nil, err
					}
					pcm := make([]byte, 8)
					return &kokoroSynthesizeResponse{AudioPCM: pcm, SampleRate: 24000}, nil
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
		KokoroLang:     "en-gb",
		KokoroSpeed:    1.0,
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tts", strings.NewReader(`{"text":"I am sorry.","emotion":"sad","intensity":1,"voice":"af_heart"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if gotReq.VoiceName != "af_heart" || gotReq.LangCode != "en-us" {
		t.Fatalf("expected overridden voice/lang, got %+v", gotReq)
	}
	if math.Abs(float64(gotReq.Speed)-0.88) > 1e-5 {
		t.Fatalf("speed = %v, want 0.88", gotReq.Speed)
	}
	if rec.Header().Get("X-Utsei-TTS-Provider") != "kokoro" {
		t.Fatalf("provider header = %q, want kokoro", rec.Header().Get("X-Utsei-TTS-Provider"))
	}
	if rec.Header().Get("X-Utsei-TTS-Pitch-Semitones") != "-0.60" {
		t.Fatalf("pitch header = %q, want -0.60", rec.Header().Get("X-Utsei-TTS-Pitch-Semitones"))
	}
	if rec.Header().Get("X-Utsei-TTS-Volume-DB") != "-2.00" {
		t.Fatalf("volume header = %q, want -2.00", rec.Header().Get("X-Utsei-TTS-Volume-DB"))
	}
	if rec.Header().Get("X-Utsei-TTS-Emotion") != "sad" {
		t.Fatalf("emotion header = %q, want sad", rec.Header().Get("X-Utsei-TTS-Emotion"))
	}
}

func TestInferEmotionFromText(t *testing.T) {
	for _, tc := range []struct {
		text string
		want string
	}{
		{text: "I'm really sorry, I feel so tired and lonely...", want: "sad"},
		{text: "Yay, that's awesome! Thank you so much!", want: "happy"},
		{text: "Stop! This is ridiculous and unacceptable!", want: "angry"},
		{text: "Whoa, seriously?! No way!", want: "surprised"},
		{text: "Breathe slowly, stay calm and rest.", want: "relaxed"},
		{text: "The server is listening on port 8080.", want: ""},
	} {
		got, intensity := inferEmotionFromText(tc.text)
		if got != tc.want {
			t.Fatalf("inferEmotionFromText(%q) = (%q, %.2f), want %q", tc.text, got, intensity, tc.want)
		}
		if tc.want != "" && (intensity < 0.45 || intensity > 0.95) {
			t.Fatalf("unexpected intensity %.2f for %q", intensity, tc.text)
		}
	}
}

func TestAutoProsodyDisabledAndStrength(t *testing.T) {
	// Without an emotion tag, text mood should adjust prosody automatically.
	autoSad := resolveTTSParamsWithOptions(ttsRequest{Text: "I'm sorry..."}, "bf_emma", "en-gb", 1.0, true, 1.0)
	if autoSad.Emotion != "sad" || autoSad.Speed >= 1.0 || autoSad.PitchSemitones >= 0 {
		t.Fatalf("expected auto-inferred sad prosody, got %+v", autoSad)
	}

	// Explicit neutral tag keeps delivery flat.
	neutral := resolveTTSParamsWithOptions(ttsRequest{Text: "I'm sorry...", Emotion: "neutral"}, "bf_emma", "en-gb", 1.0, true, 1.0)
	if neutral.Emotion != "" || neutral.Speed != 1.0 || neutral.PitchSemitones != 0 || neutral.VolumeDB != 0 {
		t.Fatalf("expected flat prosody for explicit neutral, got %+v", neutral)
	}

	// Disabling auto-prosody keeps emotion adjustment off while preserving manual overrides.
	customSpeed := 1.2
	disabled := resolveTTSParamsWithOptions(ttsRequest{Text: "Yay! Awesome!", Emotion: "happy", Speed: &customSpeed}, "bf_emma", "en-gb", 1.0, false, 1.0)
	if disabled.Emotion != "" || disabled.Speed != 1.2 || disabled.PitchSemitones != 0 || disabled.VolumeDB != 0 {
		t.Fatalf("expected disabled auto-prosody with manual speed override, got %+v", disabled)
	}

	// Strength scales prosody amplitude proportionally.
	half := resolveTTSParamsWithOptions(ttsRequest{Text: "Sorry", Emotion: "sad"}, "bf_emma", "en-gb", 1.0, true, 0.5)
	if math.Abs(half.PitchSemitones-(-0.3)) > 1e-6 || math.Abs(half.VolumeDB-(-1.0)) > 1e-6 {
		t.Fatalf("expected half-strength sad prosody, got %+v", half)
	}
}

func TestNormalizeTTSText(t *testing.T) {
	got := normalizeTTSText("  **Hello** — how are you????   `fine`...  ")
	want := "Hello, how are you? fine..."
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestFloat32PCMToWAVSmoothing(t *testing.T) {
	const numSamples = 2400 // 100ms at 24kHz
	pcm := make([]byte, numSamples*4)
	for i := 0; i < numSamples; i++ {
		binary.LittleEndian.PutUint32(pcm[i*4:i*4+4], math.Float32bits(0.5))
	}
	wav := float32PCMToWAV(pcm, 24000)
	first := int16(binary.LittleEndian.Uint16(wav[44:46]))
	last := int16(binary.LittleEndian.Uint16(wav[len(wav)-2:]))
	mid := int16(binary.LittleEndian.Uint16(wav[44+(numSamples/2)*2 : 44+(numSamples/2)*2+2]))
	if first != 0 || last != 0 {
		t.Fatalf("expected faded edges (0), got first=%d last=%d", first, last)
	}
	if mid < 25000 {
		t.Fatalf("expected peak-leveled mid sample, got %d", mid)
	}
}

func TestBuildSegmentRequests(t *testing.T) {
	reqs := buildSegmentRequests(ttsRequest{
		Text: "The build finished cleanly. I am really sorry about the delay... Yay, we are live!",
	}, maxTTSSegments)
	if len(reqs) != 3 {
		t.Fatalf("got %d segments, want 3: %+v", len(reqs), reqs)
	}
	if reqs[0].Emotion != "neutral" {
		t.Fatalf("segment 0 emotion = %q, want neutral", reqs[0].Emotion)
	}
	if reqs[1].Emotion != "sad" {
		t.Fatalf("segment 1 emotion = %q, want sad", reqs[1].Emotion)
	}
	if reqs[2].Emotion != "happy" {
		t.Fatalf("segment 2 emotion = %q, want happy", reqs[2].Emotion)
	}
}

func TestTTSSegmentedHandler(t *testing.T) {
	handler := ttsHandler(func(_ context.Context, req ttsRequest) (speechAudio, error) {
		params := resolveTTSParamsWithOptions(req, "bf_emma", "en-gb", 1.0, true, 1.0)
		return speechAudio{
			Data:           []byte("audio:" + params.Text),
			ContentType:    "audio/wav",
			Provider:       "kokoro",
			Emotion:        params.Emotion,
			PitchSemitones: params.PitchSemitones,
			VolumeDB:       params.VolumeDB,
		}, nil
	})

	body := `{"text":"Okay, done. I am sorry about that...","segmented":true}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tts", strings.NewReader(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("content-type = %q, want application/json", rec.Header().Get("Content-Type"))
	}

	var resp ttsSegmentedResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode json: %v", err)
	}
	if resp.Provider != "kokoro" || len(resp.Segments) != 2 {
		t.Fatalf("unexpected segmented response: %+v", resp)
	}
	if resp.Segments[0].Emotion != "" || resp.Segments[0].PitchSemitones != 0 {
		t.Fatalf("expected neutral first segment, got %+v", resp.Segments[0])
	}
	if resp.Segments[1].Emotion != "sad" || resp.Segments[1].PitchSemitones >= 0 {
		t.Fatalf("expected sad second segment, got %+v", resp.Segments[1])
	}
	if resp.Segments[0].AudioBase64 == "" || resp.Segments[1].AudioBase64 == "" {
		t.Fatalf("expected base64 audio in all segments: %+v", resp)
	}
}

func TestMoodChanges(t *testing.T) {
	for _, text := range []string{"I am scared. Now I am happy!", "I am scared, but I am happy you came!", "I'm scared but I'm happy you're here.", "[scared] Who is there? [happy] Oh, it's you!", "[scared] Wait, [happy] it's you!"} {
		parts := buildSegmentRequests(ttsRequest{Text: text}, 12)
		if len(parts) != 2 || parts[0].Emotion != "scared" || parts[1].Emotion != "happy" || strings.Contains(parts[0].Text+parts[1].Text, "[") {
			t.Fatalf("%s: %+v", text, parts)
		}
		fear := resolveTTSParams(parts[0], "af_heart", "", 1)
		joy := resolveTTSParams(parts[1], "af_heart", "", 1)
		if fear.VolumeDB >= joy.VolumeDB || fear.Speed >= joy.Speed || fear.PitchSemitones == joy.PitchSemitones {
			t.Fatal(fear, joy)
		}
	}
	parts := buildSegmentRequests(ttsRequest{Text: "[scared] A. [happy] B. [sad] C."}, 2)
	if len(parts) != 2 || parts[1].Text != "B. C." {
		t.Fatal(parts)
	}
}

func BenchmarkKokoroWAV(b *testing.B) {
	pcm := make([]byte, 24000*10*4)
	for i := 0; i < len(pcm); i += 4 {
		binary.LittleEndian.PutUint32(pcm[i:], math.Float32bits(float32(i%100)/200))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		float32PCMToWAV(pcm, 24000)
	}
}

func TestKokoroWAVNormalizationAndFade(t *testing.T) {
	const n = 1000
	pcm := make([]byte, n*4)
	for i := 0; i < n; i++ {
		binary.LittleEndian.PutUint32(pcm[i*4:], math.Float32bits(0.5))
	}
	binary.LittleEndian.PutUint32(pcm[400:], math.Float32bits(float32(math.Inf(1))))
	binary.LittleEndian.PutUint32(pcm[404:], math.Float32bits(float32(math.NaN())))
	wav := float32PCMToWAV(pcm, 24000)
	for i, want := range map[int]int16{0: 0, 96: 14745, 100: 0, 101: 0, 500: 29490, 903: 14745, 999: 0} {
		if got := int16(binary.LittleEndian.Uint16(wav[44+i*2:])); got != want {
			t.Errorf("sample %d = %d, want %d", i, got, want)
		}
	}
}
