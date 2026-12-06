// Command caddy is Caddy with DNS plugins (deSEC, DuckDNS, Cloudflare), used
// by CougarChat to get a Let's Encrypt certificate for a LAN-only hostname via
// the ACME DNS challenge. DNS_PROVIDER picks one (see dns/*.caddy). Versions live in go.mod so Dependabot can update them.
//
// It adds one subcommand, "healthcheck", because the distroless runtime image
// has no shell or curl for Docker's HEALTHCHECK.
package main

import (
	"fmt"
	"net/http"
	"os"
	"time"

	caddycmd "github.com/caddyserver/caddy/v2/cmd"

	_ "github.com/caddy-dns/cloudflare"
	_ "github.com/caddy-dns/desec"
	_ "github.com/caddy-dns/duckdns"
	_ "github.com/caddyserver/caddy/v2/modules/standard"
)

func init() {
	caddycmd.RegisterCommand(caddycmd.Command{
		Name:  "healthcheck",
		Short: "Exit 0 if the local Caddy answers its health endpoint (for Docker)",
		Func: func(caddycmd.Flags) (int, error) {
			url := os.Getenv("CADDY_HEALTH_URL")
			if url == "" {
				url = "http://127.0.0.1:8080/caddy-health"
			}
			c := &http.Client{Timeout: 4 * time.Second}
			resp, err := c.Get(url)
			if err != nil {
				return 1, err
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return 1, fmt.Errorf("unhealthy: HTTP %d", resp.StatusCode)
			}
			return 0, nil
		},
	})
}

func main() {
	caddycmd.Main()
}
