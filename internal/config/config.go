// Package config loads runtime configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	Addr      string // listen address, e.g. ":8080"
	DataDir   string // holds cougarchat.db, uploads/, backups/
	SecretKey string // master secret for encrypting provider API keys
	// CookieSecure: "auto" (secure when TLS or X-Forwarded-Proto=https), "true", "false".
	CookieSecure string
	// DeepInfraBaseURL is overridable for tests.
	DeepInfraBaseURL string
	LogLevel         string
}

func (c Config) DBPath() string     { return filepath.Join(c.DataDir, "cougarchat.db") }
func (c Config) UploadsDir() string { return filepath.Join(c.DataDir, "uploads") }
func (c Config) BackupsDir() string { return filepath.Join(c.DataDir, "backups") }

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

// Load reads configuration. The secret key may be given directly via
// COUGARCHAT_SECRET_KEY or as a file path via COUGARCHAT_SECRET_KEY_FILE
// (e.g. a Docker secret mounted at /run/secrets/...).
func Load() (Config, error) {
	c := Config{
		Addr:             env("COUGARCHAT_ADDR", ":8080"),
		DataDir:          env("COUGARCHAT_DATA_DIR", "/data"),
		CookieSecure:     strings.ToLower(env("COUGARCHAT_COOKIE_SECURE", "auto")),
		DeepInfraBaseURL: env("COUGARCHAT_DEEPINFRA_BASE_URL", "https://api.deepinfra.com"),
		LogLevel:         strings.ToLower(env("COUGARCHAT_LOG_LEVEL", "info")),
	}
	secret := os.Getenv("COUGARCHAT_SECRET_KEY")
	if f := os.Getenv("COUGARCHAT_SECRET_KEY_FILE"); secret == "" && f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			return c, fmt.Errorf("read COUGARCHAT_SECRET_KEY_FILE: %w", err)
		}
		secret = strings.TrimSpace(string(b))
	}
	if len(secret) < 32 {
		return c, errors.New("COUGARCHAT_SECRET_KEY (or COUGARCHAT_SECRET_KEY_FILE) must be set to at least 32 characters; generate one with: openssl rand -base64 32")
	}
	c.SecretKey = secret
	switch c.CookieSecure {
	case "auto", "true", "false":
	default:
		return c, fmt.Errorf("COUGARCHAT_COOKIE_SECURE must be auto, true or false")
	}
	return c, nil
}
