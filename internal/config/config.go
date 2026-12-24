// Package config loads runtime configuration from environment variables.
package config

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	Addr      string // listen address, e.g. ":8080"
	DataDir   string // holds cugachat.db, uploads/, backups/, live-images/
	SecretKey string // master secret for encrypting provider API keys
	// SecretKeyCreated is set when the key file didn't exist and a new key
	// was written to it on this start.
	SecretKeyCreated bool
	SecretKeyFile    string
	// CookieSecure: "auto" (secure when TLS or X-Forwarded-Proto=https), "true", "false".
	CookieSecure string
	// DeepInfraBaseURL is overridable for tests.
	DeepInfraBaseURL string
	LogLevel         string
}

func (c Config) DBPath() string     { return filepath.Join(c.DataDir, "cugachat.db") }
func (c Config) UploadsDir() string { return filepath.Join(c.DataDir, "uploads") }
func (c Config) BackupsDir() string { return filepath.Join(c.DataDir, "backups") }

// LiveImagesDir holds Live Wire's pictures. They last a week and are apart
// from the uploads, so backups of those don't include them.
func (c Config) LiveImagesDir() string { return filepath.Join(c.DataDir, "live-images") }

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

// Load reads configuration. The secret key may be given directly via
// CUGACHAT_SECRET_KEY or as a file path via CUGACHAT_SECRET_KEY_FILE.
// If that file doesn't exist yet, a random key is generated and written to it
// (the Docker image points it at its own small volume, kept apart from /data
// so database backups never contain the key).
func Load() (Config, error) {
	c := Config{
		Addr:             env("CUGACHAT_ADDR", ":8080"),
		DataDir:          env("CUGACHAT_DATA_DIR", "/data"),
		CookieSecure:     strings.ToLower(env("CUGACHAT_COOKIE_SECURE", "auto")),
		DeepInfraBaseURL: env("CUGACHAT_DEEPINFRA_BASE_URL", "https://api.deepinfra.com"),
		LogLevel:         strings.ToLower(env("CUGACHAT_LOG_LEVEL", "info")),
	}
	secret := os.Getenv("CUGACHAT_SECRET_KEY")
	if f := os.Getenv("CUGACHAT_SECRET_KEY_FILE"); secret == "" && f != "" {
		c.SecretKeyFile = f
		b, err := os.ReadFile(f)
		if errors.Is(err, fs.ErrNotExist) {
			b, err = createKeyFile(f)
			c.SecretKeyCreated = err == nil
		}
		if err != nil {
			return c, fmt.Errorf("CUGACHAT_SECRET_KEY_FILE: %w", err)
		}
		secret = strings.TrimSpace(string(b))
	}
	if len(secret) < 32 {
		return c, errors.New("CUGACHAT_SECRET_KEY (or CUGACHAT_SECRET_KEY_FILE) must be set to at least 32 characters; generate one with: openssl rand -base64 32")
	}
	c.SecretKey = secret
	switch c.CookieSecure {
	case "auto", "true", "false":
	default:
		return c, fmt.Errorf("CUGACHAT_COOKIE_SECURE must be auto, true or false")
	}
	return c, nil
}

// createKeyFile writes a new random key to path, failing if the file appeared
// in the meantime.
func createKeyFile(path string) ([]byte, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	key := []byte(base64.StdEncoding.EncodeToString(raw) + "\n")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create %s: %w", path, err)
	}
	if _, err := f.Write(key); err != nil {
		f.Close()
		os.Remove(path)
		return nil, err
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return nil, err
	}
	return key, nil
}
