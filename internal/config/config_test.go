package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretKeyFileCreatedOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret_key")
	t.Setenv("COUGARCHAT_SECRET_KEY", "")
	t.Setenv("COUGARCHAT_SECRET_KEY_FILE", path)

	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.SecretKeyCreated || len(c.SecretKey) < 32 {
		t.Fatalf("want a new key, got created=%v len=%d", c.SecretKeyCreated, len(c.SecretKey))
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("key file mode = %v, want 0600", fi.Mode().Perm())
	}

	c2, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c2.SecretKeyCreated || c2.SecretKey != c.SecretKey {
		t.Fatalf("second start must reuse the key (created=%v, same=%v)", c2.SecretKeyCreated, c2.SecretKey == c.SecretKey)
	}
}

func TestSecretKeyFromEnvWins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret_key")
	t.Setenv("COUGARCHAT_SECRET_KEY", strings.Repeat("k", 40))
	t.Setenv("COUGARCHAT_SECRET_KEY_FILE", path)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.SecretKeyCreated {
		t.Fatal("must not create a file when the key is given directly")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("key file should not exist")
	}
}

func TestSecretKeyMissingDirFails(t *testing.T) {
	t.Setenv("COUGARCHAT_SECRET_KEY", "")
	t.Setenv("COUGARCHAT_SECRET_KEY_FILE", filepath.Join(t.TempDir(), "nope", "secret_key"))
	if _, err := Load(); err == nil {
		t.Fatal("want an error when the key file's folder doesn't exist")
	}
}
