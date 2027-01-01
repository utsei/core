package config

import (
	"os"
	"strconv"
)

type Config struct {
	Port               string
	APIVersion         string
	AllowedOrigins     string
	TTSProvider        string
	TTSAutoProsody     bool
	TTSProsodyStrength float64
	EdgeTTSBinary      string
	EdgeTTSVoice       string
	KokoroGRPCAddr     string
	KokoroBin          string
	KokoroVoice        string
	KokoroLang         string
	KokoroSpeed        float64
	KokoroModel        string
	KokoroLib          string
	KokoroVoiceDir     string
	KokoroVocab        string
	STTProvider        string
	WhisperServerURL   string
	WhisperBin         string
	WhisperModel       string
	WhisperLang        string
	WhisperPrompt      string
}

func Load() Config {
	return Config{
		Port:               getenv("PORT", getenv("RELAY_ADDR", "8080")),
		APIVersion:         getenv("API_VERSION", "v1"),
		AllowedOrigins:     getenv("ALLOWED_ORIGINS", "*"),
		TTSProvider:        getenv("TTS_PROVIDER", "auto"),
		TTSAutoProsody:     getenvBool("TTS_AUTO_PROSODY", true),
		TTSProsodyStrength: getenvFloat("TTS_PROSODY_STRENGTH", 1.0),
		EdgeTTSBinary:      getenv("EDGE_TTS_BIN", "edge-tts"),
		EdgeTTSVoice:       getenv("EDGE_TTS_VOICE", "en-GB-SoniaNeural"),
		KokoroGRPCAddr:     getenv("KOKORO_GRPC_ADDR", ""),
		KokoroBin:          getenv("KOKORO_BIN", ""),
		KokoroVoice:        getenv("KOKORO_VOICE", "bf_emma"),
		KokoroLang:         getenv("KOKORO_LANG", ""),
		KokoroSpeed:        getenvFloat("KOKORO_SPEED", 1.0),
		KokoroModel:        getenv("KOKORO_MODEL", ""),
		KokoroLib:          getenv("KOKORO_LIB", ""),
		KokoroVoiceDir:     getenv("KOKORO_VOICE_DIR", ""),
		KokoroVocab:        getenv("KOKORO_VOCAB", ""),
		STTProvider:        getenv("STT_PROVIDER", "auto"),
		WhisperServerURL:   getenv("WHISPER_SERVER_URL", ""),
		WhisperBin:         getenv("WHISPER_BIN", ""),
		WhisperModel:       getenv("WHISPER_MODEL", ""),
		WhisperLang:        getenv("WHISPER_LANG", "auto"),
		WhisperPrompt:      getenv("WHISPER_PROMPT", ""),
	}
}

func (c Config) Addr() string {
	if len(c.Port) > 0 && c.Port[0] == ':' {
		return c.Port
	}
	return ":" + c.Port
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func getenvBool(key string, fallback bool) bool {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func getenvFloat(key string, fallback float64) float64 {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return fallback
	}
	return parsed
}
