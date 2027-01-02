package config

import (
	"bufio"
	"os"
	"strconv"
	"strings"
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
	SherpaServerURL    string
	SherpaLang         string
	AIModel            string
	AITimeoutSeconds   int
	AIEndpoint         string
	AIWorkerKey        string
	AISystemPrompt     string
	MemoryEnabled      bool
	MemoryFile         string
}

func Load() Config {
	loadDotEnv(".env")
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
		STTProvider:        getenv("STT_PROVIDER", "sherpa"),
		SherpaServerURL:    getenv("SHERPA_SERVER_URL", ""),
		SherpaLang:         getenv("SHERPA_LANG", "en"),
		AIModel:            getenv("AI_MODEL", "@cf/meta/llama-3.2-11b-vision-instruct"),
		AITimeoutSeconds:   getenvInt("AI_TIMEOUT_SECONDS", 120),
		AIEndpoint:         getenv("AI_ENDPOINT", ""),
		AIWorkerKey:        getenv("AI_WORKER_KEY", ""),
		MemoryEnabled:      getenvBool("MEMORY_ENABLED", false),
		MemoryFile:         getenv("MEMORY_FILE", "data/memory.json"),
		AISystemPrompt:     getenv("AI_SYSTEM_PROMPT", ""),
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

func getenvInt(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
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

func loadDotEnv(path string) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
			value = value[1 : len(value)-1]
		}
		_ = os.Setenv(key, value)
	}
}
