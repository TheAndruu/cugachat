package installer

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The real deploy files, so the tests notice if .env.example drifts.
const src = "../../deploy"

func run(t *testing.T, dst, input string, interactive bool) string {
	t.Helper()
	var out bytes.Buffer
	err := Run(Options{Src: src, Dst: dst, In: strings.NewReader(input), Out: &out, Interactive: interactive})
	if err != nil {
		t.Fatalf("Run: %v\noutput:\n%s", err, out.String())
	}
	return out.String()
}

func readEnv(t *testing.T, dst string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dst, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for l := range strings.SplitSeq(string(b), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok && !strings.HasPrefix(k, "#") {
			if _, dup := m[k]; dup {
				t.Errorf("%s set twice in .env", k)
			}
			m[k] = v
		}
	}
	return m
}

func TestDefaultsWithoutTerminal(t *testing.T) {
	dst := t.TempDir()
	out := run(t, dst, "", false)
	for _, f := range []string{"compose.yml", "update.sh", ".env.example", ".env"} {
		if _, err := os.Stat(filepath.Join(dst, f)); err != nil {
			t.Errorf("%s missing", f)
		}
	}
	if fi, _ := os.Stat(filepath.Join(dst, "update.sh")); fi.Mode().Perm()&0o100 == 0 {
		t.Error("update.sh not executable")
	}
	if fi, _ := os.Stat(filepath.Join(dst, ".env")); fi.Mode().Perm() != 0o600 {
		t.Errorf(".env mode %v, want 0600", fi.Mode().Perm())
	}
	env := readEnv(t, dst)
	if env["TZ"] != "UTC" || env["COMPOSE_PROFILES"] != "" {
		t.Errorf("unexpected env: %v", env)
	}
	if !strings.Contains(out, "http://<this computer's IP address>:8080") {
		t.Errorf("next steps missing HTTP address:\n%s", out)
	}
}

func TestHTTPOnlyWithRetries(t *testing.T) {
	dst := t.TempDir()
	// bad timezone, then a good one; bad port, then 9000; "maybe", then no.
	run(t, dst, "Mars/Base\nEurope/London\n70000\n9000\nmaybe\nn\n", true)
	env := readEnv(t, dst)
	if env["TZ"] != "Europe/London" || env["COUGARCHAT_PORT"] != "9000" || env["COMPOSE_PROFILES"] != "" {
		t.Errorf("unexpected env: %v", env)
	}
}

func TestDuckDNS(t *testing.T) {
	dst := t.TempDir()
	out := run(t, dst, "\n\ny\n1\nOurChat.duckdns.org\nsecret-token\n", true)
	env := readEnv(t, dst)
	want := map[string]string{
		"COMPOSE_PROFILES": "https", "COUGARCHAT_BIND": "127.0.0.1",
		"COUGARCHAT_HOST": "ourchat.duckdns.org", "DNS_PROVIDER": "duckdns", "DUCKDNS_TOKEN": "secret-token",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("%s = %q, want %q", k, env[k], v)
		}
	}
	if _, ok := env["ACME_CHALLENGE_DOMAIN"]; ok {
		t.Error("ACME_CHALLENGE_DOMAIN should stay commented out")
	}
	if strings.Contains(out, "secret-token") {
		t.Error("token echoed in output")
	}
}

func TestDeSECWithDelegation(t *testing.T) {
	dst := t.TempDir()
	out := run(t, dst, "America/New_York\n\ny\n3\nhttps://Chat.Example.com/\ntok\n_acme-challenge.acme.example.com.\n", true)
	env := readEnv(t, dst)
	if env["COUGARCHAT_HOST"] != "chat.example.com" || env["DESEC_TOKEN"] != "tok" ||
		env["ACME_CHALLENGE_DOMAIN"] != "_acme-challenge.acme.example.com" || env["DNS_PROVIDER"] != "desec" {
		t.Errorf("unexpected env: %v", env)
	}
	if !strings.Contains(out, "CNAME from _acme-challenge.chat.example.com") {
		t.Errorf("next steps missing the CNAME reminder:\n%s", out)
	}
}

func TestExistingEnvIsKept(t *testing.T) {
	dst := t.TempDir()
	os.WriteFile(filepath.Join(dst, ".env"), []byte("TZ=Asia/Tokyo\n"), 0o600)
	os.WriteFile(filepath.Join(dst, "compose.yml"), []byte("old"), 0o644)
	out := run(t, dst, "", true)
	if b, _ := os.ReadFile(filepath.Join(dst, ".env")); string(b) != "TZ=Asia/Tokyo\n" {
		t.Errorf(".env changed: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "compose.yml")); string(b) == "old" {
		t.Error("compose.yml not refreshed")
	}
	if !strings.Contains(out, "existing .env was kept") {
		t.Errorf("output: %s", out)
	}
}

func TestOlderInstallOnlyGetsUpdater(t *testing.T) {
	dst := t.TempDir()
	old := "secrets:\n  cougarchat_secret:\n    file: ./secrets/cougarchat_secret\n"
	os.WriteFile(filepath.Join(dst, "compose.yml"), []byte(old), 0o644)
	os.WriteFile(filepath.Join(dst, ".env"), []byte("COUGARCHAT_HOST=chat.example.com\n"), 0o600)
	out := run(t, dst, "", true)
	if b, _ := os.ReadFile(filepath.Join(dst, "compose.yml")); string(b) != old {
		t.Error("old compose.yml must be left for update.sh to replace")
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "update.sh")); !strings.Contains(string(b), "migrate_env") {
		t.Error("update.sh not installed")
	}
	if !strings.Contains(out, "./update.sh") {
		t.Errorf("output: %s", out)
	}
}

func TestMissingFolder(t *testing.T) {
	err := Run(Options{Src: src, Dst: filepath.Join(t.TempDir(), "nope"), In: strings.NewReader(""), Out: &bytes.Buffer{}})
	if err == nil || !strings.Contains(err.Error(), "-v") {
		t.Fatalf("want a hint to mount the folder, got %v", err)
	}
}

func TestEndOfInputStops(t *testing.T) {
	err := Run(Options{Src: src, Dst: t.TempDir(), In: strings.NewReader("UTC\n"), Out: &bytes.Buffer{}, Interactive: true})
	if err == nil {
		t.Fatal("want an error when input ends mid-way")
	}
}
