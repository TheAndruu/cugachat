// Command cugachat is a private, self-hosted AI chat server.
//
//	cugachat serve                     run the server (default)
//	cugachat healthcheck               exit 0 if the local server is healthy (for Docker)
//	cugachat reset-password <username> print a new temporary password for a user
//	cugachat install [--no-questions] [folder]
//	                                     copy the deploy files into folder (default
//	                                     /out) and, on a terminal, ask for .env settings
package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // distroless has no zoneinfo; this makes TZ=America/New_York work

	"cugachat/internal/auth"
	"cugachat/internal/chat"
	"cugachat/internal/config"
	"cugachat/internal/httpapi"
	"cugachat/internal/installer"
	"cugachat/internal/livewire"
	"cugachat/internal/provider"
	"cugachat/internal/provider/deepinfra"
	"cugachat/internal/secrets"
	"cugachat/internal/store"
	"cugachat/internal/tools/fetch"
	"cugachat/web"

	"golang.org/x/term"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "healthcheck":
		err = healthcheck()
	case "reset-password":
		if len(os.Args) < 3 {
			err = errors.New("usage: cugachat reset-password <username>")
		} else {
			err = resetPassword(os.Args[2])
		}
	case "install":
		err = install(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Println(version)
	default:
		err = fmt.Errorf("unknown command %q (expected serve, healthcheck, reset-password, install, version)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	switch level {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}

func serve() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := newLogger(cfg.LogLevel)
	slog.SetDefault(log)
	for _, d := range []string{cfg.DataDir, cfg.UploadsDir(), cfg.BackupsDir()} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return fmt.Errorf("create %s: %w", d, err)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()
	if n, err := st.MarkInterrupted(ctx); err == nil && n > 0 {
		log.Info("marked unfinished replies as interrupted", "count", n)
	}
	box, err := secrets.New(cfg.SecretKey)
	if err != nil {
		return err
	}
	di := deepinfra.New(cfg.DeepInfraBaseURL)
	// Built-in providers, in the order the admin screen lists them. Adding one
	// means implementing provider.Provider and listing it here. Admins can add
	// OpenAI-compatible servers themselves (see provider/custom).
	providers := provider.NewRegistry(di)
	if cfg.SecretKeyCreated {
		log.Info("created a new secret key for encrypting API keys", "file", cfg.SecretKeyFile)
		unreadable := func(name string) {
			log.Warn("a saved API key was encrypted with a different secret key and can't be read; re-enter it in Admin → Models, or restore the old key file",
				"provider", name, "file", cfg.SecretKeyFile)
		}
		for _, p := range providers.All() {
			if _, err := st.GetProviderKey(ctx, p.Info().ID); err == nil {
				unreadable(p.Info().Name)
			}
		}
		if customs, err := st.ListCustomProviders(ctx); err == nil {
			for _, c := range customs {
				if len(c.KeyEnc) > 0 {
					unreadable(c.Name)
				}
			}
		}
	}
	hub := chat.NewHub()
	chatSvc := &chat.Service{
		Store: st, Hub: hub, Providers: providers, Secrets: box, Fetcher: fetch.New(),
		UploadsDir: cfg.UploadsDir(), Log: log,
	}
	live := &livewire.Service{Store: st, Chat: chatSvc, Fetcher: chatSvc.Fetcher, ImagesDir: cfg.LiveImagesDir(), Log: log}
	static, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return err
	}
	srv := &httpapi.Server{
		Store:      st,
		Sessions:   &auth.Sessions{Store: st, CookieSecure: cfg.CookieSecure},
		Chat:       chatSvc,
		Live:       live,
		Providers:  providers,
		Log:        log,
		Static:     static,
		Version:    version,
		UploadsDir: cfg.UploadsDir(),
		BackupsDir: cfg.BackupsDir(),
		DBPath:     cfg.DBPath(),
	}

	if n, err := st.CountUsers(ctx); err != nil {
		return err
	} else if n == 0 {
		tok := auth.RandomToken(18)
		srv.SetSetupToken(tok)
		log.Warn("first run: open the app and create the admin account with this one-time setup token", "setup_token", tok)
	}

	go maintenance(ctx, st, srv, cfg, log)
	live.Start(ctx)

	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: SSE streams stay open for the length of a reply.
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.Addr, "version", version, "data", cfg.DataDir)
		errCh <- httpSrv.ListenAndServe()
	}()
	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	hub.Shutdown(sctx) // saves partial replies as interrupted
	live.Wait(sctx)
	return httpSrv.Shutdown(sctx)
}

// maintenanceHour is when the nightly jobs run, in the server's time zone (TZ).
const maintenanceHour = 3

// maintenance runs periodic jobs: trash purge, session cleanup, Live Wire
// cleanup, nightly backup, and a daily model sync that auto-disables models
// that lost ZDR.
// They run shortly after start, then nightly at maintenanceHour. The startup
// run skips the backup if a recent one exists, so restarts don't pile up
// backups.
func maintenance(ctx context.Context, st *store.Store, srv *httpapi.Server, cfg config.Config, log *slog.Logger) {
	run := func(startup bool) {
		if c, d, err := st.Purge(ctx, cfg.UploadsDir()); err != nil {
			log.Error("purge", "err", err)
		} else if c+d > 0 {
			log.Info("purged", "conversations", c, "draft_uploads", d)
		}
		if err := st.DeleteExpiredSessions(ctx); err != nil {
			log.Error("session cleanup", "err", err)
		}
		// Every refresh cleans up too; this is for when it's off.
		if err := st.PruneLive(ctx, cfg.LiveImagesDir()); err != nil {
			log.Error("live wire cleanup", "err", err)
		}
		if startup && recentBackup(cfg.BackupsDir(), 20*time.Hour) {
			log.Info("backup skipped: a recent one exists")
		} else if name, err := st.Backup(ctx, cfg.BackupsDir(), 14); err != nil {
			log.Error("backup", "err", err)
		} else {
			log.Info("backup written", "file", name)
		}
		if res, err := srv.SyncModels(ctx, ""); errors.Is(err, httpapi.ErrNoProviders) {
			// nothing configured yet
		} else if err != nil {
			log.Warn("daily model sync failed", "err", err)
		} else {
			log.Info("models synced", "total", res.Total, "added", res.Added, "auto_disabled", len(res.AutoDisabled), "failed", res.Failed)
		}
	}
	t := time.NewTimer(2 * time.Minute)
	defer t.Stop()
	startup := true
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run(startup)
			startup = false
			t.Reset(time.Until(nextAt(time.Now(), maintenanceHour)))
		}
	}
}

// nextAt is the next time after now that the local clock reads hour:00.
func nextAt(now time.Time, hour int) time.Time {
	next := time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// recentBackup reports whether the newest backup is younger than maxAge.
func recentBackup(dir string, maxAge time.Duration) bool {
	files, err := store.ListBackups(dir)
	return err == nil && len(files) > 0 && time.Since(time.UnixMilli(files[0].CreatedAt)) < maxAge
}

func healthcheck() error {
	addr := os.Getenv("CUGACHAT_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	c := &http.Client{Timeout: 4 * time.Second}
	resp, err := c.Get("http://" + net.JoinHostPort(host, port) + "/api/health")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unhealthy: HTTP %d", resp.StatusCode)
	}
	return nil
}

func resetPassword(username string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	st, err := store.Open(ctx, cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()
	u, err := st.GetUserByUsername(ctx, strings.TrimSpace(username))
	if err != nil {
		return fmt.Errorf("user %q: %w", username, err)
	}
	temp := auth.RandomPassword()
	hash, err := auth.HashPassword(temp)
	if err != nil {
		return err
	}
	if err := st.SetPassword(ctx, u.ID, hash, true); err != nil {
		return err
	}
	_ = st.DeleteUserSessions(ctx, u.ID, nil)
	fmt.Printf("Temporary password for %s: %s\n(they'll be asked to change it at sign-in)\n", u.Username, temp)
	return nil
}

// install copies the deploy files shipped in the image into a mounted folder:
//
//	docker run --rm -it --user "$(id -u):$(id -g)" -v "$PWD:/out" ghcr.io/theandruu/cugachat:stable install
func install(args []string) error {
	dst := "/out"
	ask := true
	for _, a := range args {
		switch {
		case a == "--no-questions":
			ask = false
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("unknown option %q (expected --no-questions)", a)
		default:
			dst = a
		}
	}
	src := os.Getenv("CUGACHAT_DEPLOY_DIR")
	if src == "" {
		src = "/deploy"
	}
	fd := int(os.Stdin.Fd())
	interactive := ask && term.IsTerminal(fd)
	o := installer.Options{Src: src, Dst: dst, In: os.Stdin, Out: os.Stdout, Interactive: interactive}
	if interactive {
		o.ReadSecret = func() (string, error) {
			b, err := term.ReadPassword(fd)
			return string(b), err
		}
	}
	return installer.Run(o)
}
