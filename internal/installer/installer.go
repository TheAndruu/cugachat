// Package installer implements `cougarchat install`: it copies the deploy
// files shipped in the image (/deploy) into a folder mounted from the host and,
// when run interactively, asks a few questions to fill in .env.
package installer

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Options configure a run.
type Options struct {
	Src         string    // folder holding compose.yml, update.sh, .env.example
	Dst         string    // install folder (mounted from the host)
	In          io.Reader // answers
	Out         io.Writer // prompts and messages
	Interactive bool      // ask questions; otherwise use defaults
	// ReadSecret reads a token without echoing it. Nil means read a normal line.
	ReadSecret func() (string, error)
}

// managed files are replaced on every install/update; .env never is.
var managed = []struct {
	name string
	mode os.FileMode
}{
	{"compose.yml", 0o644},
	{"update.sh", 0o755},
	{".env.example", 0o644},
}

// Run installs (or refreshes) the deploy files in o.Dst.
func Run(o Options) error {
	if fi, err := os.Stat(o.Dst); err != nil || !fi.IsDir() {
		return fmt.Errorf("install folder %s not found; mount your folder with -v \"$PWD:%s\"", o.Dst, o.Dst)
	}
	// An install from before compose.yml shipped in the image needs update.sh
	// to carry its settings into .env before the new compose.yml takes over.
	if old, err := os.ReadFile(filepath.Join(o.Dst, "compose.yml")); err == nil && strings.Contains(string(old), "secrets/cougarchat_secret") {
		for _, f := range managed[1:] { // update.sh and .env.example only
			b, err := os.ReadFile(filepath.Join(o.Src, f.name))
			if err != nil {
				return fmt.Errorf("read %s from the image: %w", f.name, err)
			}
			if err := writeFile(filepath.Join(o.Dst, f.name), b, f.mode); err != nil {
				return err
			}
		}
		fmt.Fprintf(o.Out, "This folder has an older CougarChat install. Updated update.sh; your compose.yml and .env were kept.\n\n"+
			"Next: ./update.sh   (it moves your settings into .env and switches to the new compose.yml)\n")
		return nil
	}
	for _, f := range managed {
		b, err := os.ReadFile(filepath.Join(o.Src, f.name))
		if err != nil {
			return fmt.Errorf("read %s from the image: %w", f.name, err)
		}
		if err := writeFile(filepath.Join(o.Dst, f.name), b, f.mode); err != nil {
			return err
		}
	}
	envPath := filepath.Join(o.Dst, ".env")
	if _, err := os.Stat(envPath); err == nil {
		fmt.Fprintf(o.Out, "Updated compose.yml, update.sh and .env.example. Your existing .env was kept.\n\n")
		fmt.Fprintf(o.Out, "Next: docker compose up -d\n")
		return nil
	}
	example, err := os.ReadFile(filepath.Join(o.Src, ".env.example"))
	if err != nil {
		return err
	}
	a := answers{TZ: "UTC", Port: "8080"}
	if o.Interactive {
		if err := ask(o, &a); err != nil {
			return err
		}
	}
	env := a.apply(string(example))
	if err := writeFile(envPath, []byte(env), 0o600); err != nil {
		return err
	}
	fmt.Fprint(o.Out, a.nextSteps())
	if os.Getuid() == 65532 {
		fmt.Fprintf(o.Out, "\nNote: the files belong to the container's user (65532). Next time add --user \"$(id -u):$(id -g)\" so they're yours.\n")
	}
	return nil
}

func writeFile(path string, b []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Chmod(tmp, mode); err != nil { // WriteFile's mode is masked by umask
		return err
	}
	return os.Rename(tmp, path)
}

type answers struct {
	TZ, Port string
	HTTPS    bool
	Host     string
	Provider string // duckdns, cloudflare, desec
	Token    string
	// Challenge is ACME_CHALLENGE_DOMAIN for deSEC delegation (may be empty).
	Challenge string
}

var tokenVar = map[string]string{
	"duckdns":    "DUCKDNS_TOKEN",
	"cloudflare": "CLOUDFLARE_API_TOKEN",
	"desec":      "DESEC_TOKEN",
}

// apply fills the answers into the .env.example text: an existing line
// "KEY=..." or "#KEY=..." is replaced, otherwise the setting is appended.
func (a answers) apply(example string) string {
	set := [][2]string{{"TZ", a.TZ}}
	if a.Port != "8080" {
		set = append(set, [2]string{"COUGARCHAT_PORT", a.Port})
	}
	if a.HTTPS {
		set = append(set,
			[2]string{"COMPOSE_PROFILES", "https"},
			[2]string{"COUGARCHAT_BIND", "127.0.0.1"},
			[2]string{"COUGARCHAT_HOST", a.Host},
			[2]string{"DNS_PROVIDER", a.Provider},
			[2]string{tokenVar[a.Provider], a.Token},
		)
		if a.Challenge != "" {
			set = append(set, [2]string{"ACME_CHALLENGE_DOMAIN", a.Challenge})
		}
	}
	lines := strings.Split(strings.TrimRight(example, "\n"), "\n")
	for _, kv := range set {
		re := regexp.MustCompile(`^#?` + regexp.QuoteMeta(kv[0]) + `=`)
		done := false
		for i, l := range lines {
			if re.MatchString(l) {
				lines[i] = kv[0] + "=" + kv[1]
				done = true
				break
			}
		}
		if !done {
			lines = append(lines, kv[0]+"="+kv[1])
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

func (a answers) nextSteps() string {
	var b strings.Builder
	b.WriteString("\nSaved your settings in .env (you can edit it any time).\n\n")
	if a.HTTPS {
		b.WriteString("Before starting, make sure the DNS is set up:\n")
		switch a.Provider {
		case "duckdns":
			b.WriteString("  On duckdns.org, set \"current ip\" for your name to this computer's local IP address.\n")
		case "cloudflare":
			fmt.Fprintf(&b, "  In Cloudflare, an A record for %s pointing to this computer's local IP, proxy off (grey cloud).\n", a.Host)
		case "desec":
			fmt.Fprintf(&b, "  An A record for %s pointing to this computer's local IP", a.Host)
			if a.Challenge != "" {
				fmt.Fprintf(&b, ",\n  and a CNAME from _acme-challenge.%s to %s.", a.Host, a.Challenge)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("Next:\n")
	b.WriteString("  docker compose up -d\n")
	b.WriteString("  docker compose logs cougarchat | grep setup_token\n\n")
	if a.HTTPS {
		wait := map[string]string{"duckdns": "a few minutes", "cloudflare": "about a minute", "desec": "about 15-20 minutes"}[a.Provider]
		fmt.Fprintf(&b, "Then open https://%s once the certificate arrives (%s;\n  watch with: docker compose logs -f caddy).\n", a.Host, wait)
	} else {
		fmt.Fprintf(&b, "Then open http://<this computer's IP address>:%s and paste the setup token.\n", a.Port)
	}
	b.WriteString("\nOptional, on Linux: sudo ./update.sh --install-timer   (automatic nightly updates)\n")
	return b.String()
}

var errEOF = errors.New("no more input")

type prompter struct {
	r   *bufio.Reader
	out io.Writer
}

func (p prompter) line(q, def string) (string, error) {
	if def != "" {
		fmt.Fprintf(p.out, "%s [%s]: ", q, def)
	} else {
		fmt.Fprintf(p.out, "%s: ", q)
	}
	s, err := p.r.ReadString('\n')
	if err != nil && (err != io.EOF || s == "") {
		return "", errEOF
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return def, nil
	}
	return s, nil
}

// until asks q until check accepts the answer.
func (p prompter) until(q, def string, check func(string) (string, error)) (string, error) {
	for {
		s, err := p.line(q, def)
		if err != nil {
			return "", err
		}
		v, cerr := check(s)
		if cerr == nil {
			return v, nil
		}
		fmt.Fprintf(p.out, "  %v\n", cerr)
	}
}

var hostRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$`)

func ask(o Options, a *answers) error {
	p := prompter{r: bufio.NewReader(o.In), out: o.Out}
	fmt.Fprintf(o.Out, "CougarChat setup. Press Enter to accept the [default].\n\n")

	var err error
	a.TZ, err = p.until("Timezone (e.g. America/New_York, Europe/London)", "UTC", func(s string) (string, error) {
		if _, err := time.LoadLocation(s); err != nil {
			return "", fmt.Errorf("unknown timezone %q", s)
		}
		return s, nil
	})
	if err != nil {
		return err
	}
	a.Port, err = p.until("Port for the plain HTTP address", "8080", func(s string) (string, error) {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("enter a number from 1 to 65535")
		}
		return strconv.Itoa(n), nil
	})
	if err != nil {
		return err
	}

	fmt.Fprintf(o.Out, "\nHTTPS encrypts traffic on your Wi-Fi and lets phones add CougarChat to their\n"+
		"home screen. It needs a free DuckDNS name or a domain you own, and keeps\n"+
		"everything local: nothing is opened to the internet. You can skip it now and\n"+
		"add it later (see the README).\n\n")
	yes, err := p.until("Set up HTTPS now? (y/n)", "n", yesNo)
	if err != nil {
		return err
	}
	if yes != "y" {
		return nil
	}
	a.HTTPS = true

	fmt.Fprintf(o.Out, "\nWhich DNS service will prove you own the name?\n"+
		"  1) DuckDNS     free name like ourchat.duckdns.org, no domain needed\n"+
		"  2) Cloudflare  your own domain, with its DNS at Cloudflare\n"+
		"  3) deSEC       your own domain elsewhere, with the check handed to deSEC\n")
	choice, err := p.until("Choose 1, 2 or 3", "1", func(s string) (string, error) {
		switch s {
		case "1", "2", "3":
			return s, nil
		}
		return "", fmt.Errorf("enter 1, 2 or 3")
	})
	if err != nil {
		return err
	}
	a.Provider = map[string]string{"1": "duckdns", "2": "cloudflare", "3": "desec"}[choice]

	if a.Provider == "duckdns" {
		a.Host, err = p.until("Your DuckDNS name (e.g. ourchat)", "", func(s string) (string, error) {
			s = strings.TrimSuffix(strings.ToLower(s), ".duckdns.org")
			if s == "" || !hostRe.MatchString(s+".duckdns.org") {
				return "", fmt.Errorf("enter the name you created on duckdns.org")
			}
			return s + ".duckdns.org", nil
		})
	} else {
		a.Host, err = p.until("The address people will open (e.g. chat.example.com)", "", func(s string) (string, error) {
			s = strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://"), "/"))
			if !hostRe.MatchString(s) {
				return "", fmt.Errorf("enter a name like chat.example.com")
			}
			return s, nil
		})
	}
	if err != nil {
		return err
	}

	tokenHelp := map[string]string{
		"duckdns":    "DuckDNS token (shown at the top of your duckdns.org page)",
		"cloudflare": "Cloudflare API token (My Profile → API Tokens → Edit zone DNS)",
		"desec":      "deSEC token (desec.io → Token management)",
	}[a.Provider]
	for a.Token == "" {
		fmt.Fprintf(o.Out, "%s (hidden): ", tokenHelp)
		var t string
		if o.ReadSecret != nil {
			t, err = o.ReadSecret()
			fmt.Fprintln(o.Out)
		} else {
			t, err = p.r.ReadString('\n')
			if err == io.EOF && t != "" {
				err = nil
			}
		}
		if err != nil {
			return errEOF
		}
		a.Token = strings.TrimSpace(t)
		if a.Token == "" {
			fmt.Fprintln(o.Out, "  a token is needed for the certificate")
		}
	}

	if a.Provider == "desec" {
		fmt.Fprintf(o.Out, "\nIf your domain's DNS isn't at deSEC, _acme-challenge.%s is a CNAME to a\n"+
			"name at deSEC (e.g. _acme-challenge.acme.example.com). Enter that target, or\n"+
			"leave it empty if the domain itself is hosted at deSEC.\n", a.Host)
		a.Challenge, err = p.until("CNAME target", "", func(s string) (string, error) {
			s = strings.TrimSuffix(strings.ToLower(s), ".")
			if s != "" && !hostRe.MatchString(strings.TrimPrefix(s, "_")) {
				return "", fmt.Errorf("enter a name like _acme-challenge.acme.example.com")
			}
			return s, nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func yesNo(s string) (string, error) {
	switch strings.ToLower(s) {
	case "y", "yes":
		return "y", nil
	case "n", "no":
		return "n", nil
	}
	return "", fmt.Errorf("enter y or n")
}
