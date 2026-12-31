package config

import "os"

type Config struct {
	Port           string
	APIVersion     string
	AllowedOrigins string
}

func Load() Config {
	return Config{
		Port:           getenv("PORT", getenv("RELAY_ADDR", "8080")),
		APIVersion:     getenv("API_VERSION", "v1"),
		AllowedOrigins: getenv("ALLOWED_ORIGINS", "*"),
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
