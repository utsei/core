package main

import (
	"context"
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/chasedputnam/go-kokoro-tts/pkg/api"
	"github.com/chasedputnam/go-kokoro-tts/pkg/model"
	"github.com/chasedputnam/go-kokoro-tts/pkg/text"
	"github.com/chasedputnam/go-kokoro-tts/pkg/voice"
	"github.com/chasedputnam/go-kokoro-tts/proto/tts"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const kokoroSampleRate = 24000

type ttsServer struct {
	tts.UnimplementedTTSServiceServer
	pipeline *api.Pipeline
	chunker  *text.Chunker
	voices   *voice.BinaryVoiceLoader
	slot     chan struct{}
	cache    map[string]api.VoiceProfile
}

func (s *ttsServer) loadVoice(spec string) (api.VoiceProfile, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		spec = "bf_emma"
	}

	if p, ok := s.cache[spec]; ok {
		return p, nil
	}

	var profiles []api.VoiceProfile
	var weights []float32
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		nw := strings.SplitN(part, ":", 2)
		name := strings.TrimSpace(nw[0])
		if name == "" {
			continue
		}
		weight := float32(100.0)
		if len(nw) == 2 {
			w, err := strconv.ParseFloat(strings.TrimSpace(nw[1]), 32)
			if err != nil || w <= 0 {
				return nil, fmt.Errorf("invalid weight in voice %q", part)
			}
			weight = float32(w)
		}
		p, err := s.voices.Load(name)
		if err != nil {
			return nil, err
		}
		profiles = append(profiles, p)
		weights = append(weights, weight)
	}

	var resolved api.VoiceProfile
	switch len(profiles) {
	case 0:
		return nil, fmt.Errorf("no valid voices specified in %q", spec)
	case 1:
		resolved = profiles[0]
	default:
		var err error
		resolved, err = voice.BlendVoices(profiles, weights)
		if err != nil {
			return nil, err
		}
	}

	if len(s.cache) >= 16 {
		clear(s.cache)
	}
	s.cache[spec] = resolved
	return resolved, nil
}

func (s *ttsServer) Synthesize(ctx context.Context, req *tts.SynthesizeRequest) (*tts.SynthesizeResponse, error) {
	input := strings.TrimSpace(req.GetText())
	if input == "" {
		return nil, status.Error(codes.InvalidArgument, "text is required")
	}
	lang := strings.TrimSpace(req.GetLangCode())
	if lang == "" {
		lang = "en-us"
	}
	speed := req.GetSpeed()
	if speed <= 0 {
		speed = 1.0
	} else if speed < 0.5 {
		speed = 0.5
	} else if speed > 2.0 {
		speed = 2.0
	}

	// One active inference owns the pipeline and voice cache.
	select {
	case s.slot <- struct{}{}:
		defer func() { <-s.slot }()
	case <-ctx.Done():
		return nil, status.FromContextError(ctx.Err()).Err()
	}

	profile, err := s.loadVoice(req.GetVoiceName())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "load voice: %v", err)
	}

	chunks := s.chunker.Chunk(input)
	pauseSamples := (kokoroSampleRate * 180) / 1000
	var pcm []byte
	for i, chunk := range chunks {
		if err := ctx.Err(); err != nil {
			return nil, status.FromContextError(err).Err()
		}
		samples, err := s.pipeline.Synthesize(chunk, lang, profile, speed)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "synthesize: %v", err)
		}
		if len(samples) == 0 {
			continue
		}
		extra := len(samples) * 4
		if len(pcm) > 0 {
			extra += pauseSamples * 4
		}
		pcm = slices.Grow(pcm, extra)
		applyChunkFade(samples, (kokoroSampleRate*10)/1000)
		if i > 0 && len(pcm) > 0 {
			pcm = append(pcm, make([]byte, pauseSamples*4)...)
		}
		for _, sample := range samples {
			pcm = binary.LittleEndian.AppendUint32(pcm, math.Float32bits(sample))
		}
	}
	if len(pcm) == 0 {
		return nil, status.Error(codes.Internal, "no audio generated")
	}

	return &tts.SynthesizeResponse{
		AudioPcm:   pcm,
		SampleRate: kokoroSampleRate,
	}, nil
}

func applyChunkFade(samples []float32, fadeLen int) {
	if fadeLen <= 0 || len(samples) < fadeLen*2 {
		return
	}
	for i := 0; i < fadeLen; i++ {
		gain := float32(i) / float32(fadeLen)
		samples[i] *= gain
		samples[len(samples)-1-i] *= gain
	}
}

func main() {
	var (
		addr      string
		libPath   string
		modelPath string
		voiceDir  string
		vocabPath string
		useCUDA   bool
	)

	flag.StringVar(&addr, "addr", ":50051", "gRPC listen address")
	flag.StringVar(&libPath, "lib", "/usr/local/lib/libonnxruntime.so", "Path to ONNX Runtime shared library")
	flag.StringVar(&modelPath, "model", "/models/kokoro-v0_19.onnx", "Path to Kokoro ONNX model")
	flag.StringVar(&voiceDir, "voice-dir", "/models/voices", "Directory containing voice .bin profiles")
	flag.StringVar(&vocabPath, "vocab", "", "Optional path to vocab.json")
	flag.BoolVar(&useCUDA, "cuda", false, "Enable CUDA GPU acceleration")
	flag.Parse()

	var vocab map[rune]int64
	if vocabPath != "" {
		var err error
		vocab, err = text.LoadVocabulary(vocabPath)
		if err != nil {
			log.Fatalf("failed to load vocab: %v", err)
		}
	}

	log.Printf("loading Kokoro ONNX engine (model=%s, lib=%s)...", modelPath, libPath)
	engine, err := model.NewONNXEngine(libPath, modelPath, model.EngineOptions{UseCUDA: useCUDA})
	if err != nil {
		log.Fatalf("failed to initialize ONNX engine: %v", err)
	}
	defer engine.Close()

	pipeline := api.NewPipeline(
		text.NewBasicEnglishNormalizer(),
		text.NewESpeakPhonemizer(),
		text.NewTokenizer(vocab),
		engine,
	)

	lis, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("listen %s: %v", addr, err)
	}

	grpcServer := grpc.NewServer()
	tts.RegisterTTSServiceServer(grpcServer, &ttsServer{
		pipeline: pipeline,
		chunker:  text.NewChunker(300),
		voices:   voice.NewBinaryVoiceLoader(voiceDir),
		slot:     make(chan struct{}, 1),
		cache:    make(map[string]api.VoiceProfile),
	})

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Println("shutting down go-kokoro-tts server...")
		grpcServer.GracefulStop()
	}()

	log.Printf("go-kokoro-tts gRPC server listening on %s (voices=%s)", addr, voiceDir)
	if err := grpcServer.Serve(lis); err != nil {
		log.Fatalf("serve: %v", err)
	}
}
