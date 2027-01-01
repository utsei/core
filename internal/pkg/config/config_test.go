package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnv(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	content := "# comment\nAI_ENDPOINT=https://worker.example.dev\nexport AI_WORKER_KEY=\"secret-123\"\nEXISTING_VAR=from-file\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	t.Setenv("EXISTING_VAR", "from-shell")
	origEndpoint, hadEndpoint := os.LookupEnv("AI_ENDPOINT")
	origKey, hadKey := os.LookupEnv("AI_WORKER_KEY")
	_ = os.Unsetenv("AI_ENDPOINT")
	_ = os.Unsetenv("AI_WORKER_KEY")
	t.Cleanup(func() {
		if hadEndpoint {
			_ = os.Setenv("AI_ENDPOINT", origEndpoint)
		} else {
			_ = os.Unsetenv("AI_ENDPOINT")
		}
		if hadKey {
			_ = os.Setenv("AI_WORKER_KEY", origKey)
		} else {
			_ = os.Unsetenv("AI_WORKER_KEY")
		}
	})

	loadDotEnv(envPath)

	if got := os.Getenv("AI_ENDPOINT"); got != "https://worker.example.dev" {
		t.Errorf("AI_ENDPOINT = %q, want https://worker.example.dev", got)
	}
	if got := os.Getenv("AI_WORKER_KEY"); got != "secret-123" {
		t.Errorf("AI_WORKER_KEY = %q, want secret-123", got)
	}
	if got := os.Getenv("EXISTING_VAR"); got != "from-shell" {
		t.Errorf("EXISTING_VAR = %q, want from-shell (shell env must take precedence)", got)
	}
}
