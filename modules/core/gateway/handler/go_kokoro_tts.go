package handler

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"
)

const (
	kokoroSynthesizeMethod = "/tts.TTSService/Synthesize"
	kokoroDefaultRate      = 24000
	kokoroMaxGRPCMsgBytes  = 32 << 20
)

type kokoroSynthesizeRequest struct {
	Text      string
	VoiceName string
	LangCode  string
	Speed     float32
}

type kokoroSynthesizeResponse struct {
	AudioPCM   []byte
	SampleRate int32
}

// kokoroProtoCodec encodes and decodes chasedputnam/go-kokoro-tts/proto/tts
// messages directly via protowire so Core stays on Go 1.23 with CGO_ENABLED=0.
type kokoroProtoCodec struct{}

func (kokoroProtoCodec) Name() string { return "proto" }

func (kokoroProtoCodec) Marshal(v any) ([]byte, error) {
	req, ok := v.(*kokoroSynthesizeRequest)
	if !ok {
		return nil, fmt.Errorf("unexpected Kokoro request type %T", v)
	}
	var b []byte
	if req.Text != "" {
		b = protowire.AppendTag(b, 1, protowire.BytesType)
		b = protowire.AppendString(b, req.Text)
	}
	if req.VoiceName != "" {
		b = protowire.AppendTag(b, 2, protowire.BytesType)
		b = protowire.AppendString(b, req.VoiceName)
	}
	if req.LangCode != "" {
		b = protowire.AppendTag(b, 3, protowire.BytesType)
		b = protowire.AppendString(b, req.LangCode)
	}
	if req.Speed != 0 {
		b = protowire.AppendTag(b, 4, protowire.Fixed32Type)
		b = protowire.AppendFixed32(b, math.Float32bits(req.Speed))
	}
	return b, nil
}

func (kokoroProtoCodec) Unmarshal(data []byte, v any) error {
	resp, ok := v.(*kokoroSynthesizeResponse)
	if !ok {
		return fmt.Errorf("unexpected Kokoro response type %T", v)
	}
	resp.AudioPCM = nil
	resp.SampleRate = 0

	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return protowire.ParseError(n)
		}
		data = data[n:]

		switch num {
		case 1:
			if typ != protowire.BytesType {
				return fmt.Errorf("kokoro audio_pcm has unexpected wire type %d", typ)
			}
			val, vn := protowire.ConsumeBytes(data)
			if vn < 0 {
				return protowire.ParseError(vn)
			}
			resp.AudioPCM = append(resp.AudioPCM[:0], val...)
			data = data[vn:]
		case 2:
			if typ != protowire.VarintType {
				return fmt.Errorf("kokoro sample_rate has unexpected wire type %d", typ)
			}
			val, vn := protowire.ConsumeVarint(data)
			if vn < 0 {
				return protowire.ParseError(vn)
			}
			resp.SampleRate = int32(val)
			data = data[vn:]
		default:
			vn := protowire.ConsumeFieldValue(num, typ, data)
			if vn < 0 {
				return protowire.ParseError(vn)
			}
			data = data[vn:]
		}
	}
	return nil
}

func newKokoroGRPCSynthesizer(cfg TTSConfig, addr string) (providerSynthesizer, error) {
	conn, err := grpc.NewClient(
		addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(
			grpc.ForceCodec(kokoroProtoCodec{}),
			grpc.MaxCallRecvMsgSize(kokoroMaxGRPCMsgBytes),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("invalid KOKORO_GRPC_ADDR %q: %w", addr, err)
	}

	baseVoice, baseLang, baseSpeed := normalizeKokoroParams(cfg)
	autoProsody, strength := normalizeProsodyOptions(cfg)
	return func(ctx context.Context, req ttsRequest) (speechAudio, error) {
		params := resolveTTSParamsWithOptions(req, baseVoice, baseLang, baseSpeed, autoProsody, strength)
		lang := params.Lang
		if lang == "" {
			lang = inferKokoroLang(params.Voice)
		}
		var resp kokoroSynthesizeResponse
		err := conn.Invoke(ctx, kokoroSynthesizeMethod, &kokoroSynthesizeRequest{
			Text:      params.Text,
			VoiceName: params.Voice,
			LangCode:  lang,
			Speed:     float32(params.Speed),
		}, &resp)
		if err != nil {
			if ctx.Err() != nil {
				return speechAudio{}, ctx.Err()
			}
			if st, ok := status.FromError(err); ok {
				switch st.Code() {
				case codes.Unavailable:
					return speechAudio{}, fmt.Errorf("%w: %s", errKokoroUnavailable, st.Message())
				case codes.DeadlineExceeded:
					return speechAudio{}, context.DeadlineExceeded
				}
			}
			return speechAudio{}, fmt.Errorf("Kokoro gRPC failed: %w", err)
		}
		if len(resp.AudioPCM) == 0 {
			return speechAudio{}, errKokoroUnavailable
		}
		if len(resp.AudioPCM) > maxTTSAudioBytes*2 {
			return speechAudio{}, fmt.Errorf("Kokoro PCM audio exceeded limit")
		}
		sampleRate := int(resp.SampleRate)
		if sampleRate <= 0 {
			sampleRate = kokoroDefaultRate
		}
		wav := float32PCMToWAV(resp.AudioPCM, sampleRate)
		if len(wav) == 0 {
			return speechAudio{}, errKokoroUnavailable
		}
		return speechAudio{
			Data:           wav,
			ContentType:    "audio/wav",
			Provider:       "kokoro",
			Emotion:        params.Emotion,
			PitchSemitones: params.PitchSemitones,
			VolumeDB:       params.VolumeDB,
		}, nil
	}, nil
}

func newKokoroCLISynthesizer(cfg TTSConfig, binary string) providerSynthesizer {
	baseVoice, baseLang, baseSpeed := normalizeKokoroParams(cfg)
	autoProsody, strength := normalizeProsodyOptions(cfg)
	modelPath := strings.TrimSpace(cfg.KokoroModel)
	libPath := strings.TrimSpace(cfg.KokoroLib)
	voiceDir := strings.TrimSpace(cfg.KokoroVoiceDir)
	vocabPath := strings.TrimSpace(cfg.KokoroVocab)

	return func(ctx context.Context, req ttsRequest) (speechAudio, error) {
		params := resolveTTSParamsWithOptions(req, baseVoice, baseLang, baseSpeed, autoProsody, strength)
		speedStr := strconv.FormatFloat(params.Speed, 'f', -1, 64)

		tmpDir, err := os.MkdirTemp("", "utsei-kokoro-*")
		if err != nil {
			return speechAudio{}, err
		}
		defer os.RemoveAll(tmpDir)

		outBase := filepath.Join(tmpDir, "speech")
		args := []string{
			"--text", "-",
			"--voice", params.Voice,
			"--speed", speedStr,
			"--format", "wav",
			"--out", outBase,
		}
		if modelPath != "" {
			args = append(args, "--model", modelPath)
		}
		if libPath != "" {
			args = append(args, "--lib", libPath)
		}
		if voiceDir != "" {
			args = append(args, "--voice-dir", voiceDir)
		}
		if vocabPath != "" {
			args = append(args, "--vocab", vocabPath)
		}

		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Stdin = strings.NewReader(params.Text)
		output, err := cmd.CombinedOutput()
		if ctx.Err() != nil {
			return speechAudio{}, ctx.Err()
		}
		if err != nil {
			if errors.Is(err, exec.ErrNotFound) {
				return speechAudio{}, err
			}
			detail := lastStderrLine(output)
			if detail != "" {
				return speechAudio{}, fmt.Errorf("go-kokoro-tts CLI failed: %w: %s", err, detail)
			}
			return speechAudio{}, fmt.Errorf("go-kokoro-tts CLI failed: %w", err)
		}

		wavPath := outBase + ".wav"
		wav, err := os.ReadFile(wavPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				wav, err = os.ReadFile(outBase)
			}
			if err != nil {
				return speechAudio{}, fmt.Errorf("read go-kokoro-tts output: %w", err)
			}
		}
		if len(wav) == 0 {
			return speechAudio{}, errKokoroUnavailable
		}
		if len(wav) > maxTTSAudioBytes {
			return speechAudio{}, fmt.Errorf("Kokoro WAV output exceeded %d bytes", maxTTSAudioBytes)
		}
		return speechAudio{
			Data:           wav,
			ContentType:    "audio/wav",
			Provider:       "kokoro",
			Emotion:        params.Emotion,
			PitchSemitones: params.PitchSemitones,
			VolumeDB:       params.VolumeDB,
		}, nil
	}
}

func normalizeKokoroParams(cfg TTSConfig) (voice, lang string, speed float64) {
	voice = strings.TrimSpace(cfg.KokoroVoice)
	if voice == "" {
		voice = defaultKokoroVoice
	}
	lang = strings.TrimSpace(cfg.KokoroLang)
	if lang == "" {
		lang = inferKokoroLang(voice)
	}
	speed = cfg.KokoroSpeed
	if speed <= 0 {
		speed = defaultKokoroSpeed
	} else if speed < 0.5 {
		speed = 0.5
	} else if speed > 2.0 {
		speed = 2.0
	}
	return voice, lang, speed
}

func inferKokoroLang(voice string) string {
	// Kokoro voice IDs use prefix "b" for British English (e.g. bf_emma),
	// and support blended strings like "af_sarah:60,am_adam:40".
	first := strings.ToLower(strings.TrimSpace(strings.Split(voice, ",")[0]))
	if strings.HasPrefix(first, "b") {
		return "en-gb"
	}
	return "en-us"
}

// float32PCMToWAV encodes raw IEEE 754 little-endian float32 mono PCM into a
// standard 16-bit PCM RIFF/WAVE buffer with an even byte length.
func float32PCMToWAV(pcm []byte, sampleRate int) []byte {
	numSamples := len(pcm) / 4
	if numSamples == 0 {
		return nil
	}
	dataSize := numSamples * 2
	wav := make([]byte, 44+dataSize)

	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(36+dataSize))
	copy(wav[8:12], "WAVE")
	copy(wav[12:16], "fmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16) // PCM chunk size
	binary.LittleEndian.PutUint16(wav[20:22], 1)  // PCM format
	binary.LittleEndian.PutUint16(wav[22:24], 1)  // mono
	binary.LittleEndian.PutUint32(wav[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(wav[28:32], uint32(sampleRate*2)) // byte rate
	binary.LittleEndian.PutUint16(wav[32:34], 2)                    // block align
	binary.LittleEndian.PutUint16(wav[34:36], 16)                   // bits per sample
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], uint32(dataSize))

	samples := make([]float64, numSamples)
	var peak float64
	for i := 0; i < numSamples; i++ {
		bits := binary.LittleEndian.Uint32(pcm[i*4 : i*4+4])
		sample := float64(math.Float32frombits(bits))
		if math.IsNaN(sample) || math.IsInf(sample, 0) {
			sample = 0
		}
		samples[i] = sample
		if abs := math.Abs(sample); abs > peak {
			peak = abs
		}
	}

	if numSamples >= sampleRate/100 && sampleRate > 0 {
		// Prevent harsh clipping and level overly quiet utterances slightly without boosting silence.
		const targetPeak = 0.92
		if peak > targetPeak || (peak > 0.08 && peak < 0.65) {
			gain := targetPeak / peak
			if gain > 1.8 {
				gain = 1.8
			}
			for i := range samples {
				samples[i] *= gain
			}
		}
		fadeLen := (sampleRate * 8) / 1000
		if fadeLen > 0 && numSamples >= fadeLen*2 {
			for i := 0; i < fadeLen; i++ {
				fade := float64(i) / float64(fadeLen)
				samples[i] *= fade
				samples[numSamples-1-i] *= fade
			}
		}
	}

	for i, sample := range samples {
		if sample > 1.0 {
			sample = 1.0
		} else if sample < -1.0 {
			sample = -1.0
		}
		binary.LittleEndian.PutUint16(wav[44+i*2:44+i*2+2], uint16(int16(math.Round(sample*32767.0))))
	}
	return wav
}
