// Command music is the server: JSON API + embedded SPA, backed by SQLite.
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/trick77/ship/kit/httpx"
	"github.com/trick77/ship/kit/logging"
	"github.com/trick77/ship/kit/version"

	"github.com/trick77/music/internal/auth"
	"github.com/trick77/music/internal/config"
	"github.com/trick77/music/internal/httpapi"
	"github.com/trick77/music/internal/store"
	"github.com/trick77/music/web"
)

// shutdownTimeout is how long in-flight requests get to finish after SIGTERM.
const shutdownTimeout = 10 * time.Second

func main() {
	// The container probe: the runtime image has no shell or wget. Before the
	// config, so a bad unrelated variable does not read as an unhealthy server.
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(httpx.Healthcheck(httpx.LocalURL(config.ListenAddr(), "/healthz")))
	}
	setupLogging(os.Getenv("BACKEND_LOG_LEVEL"), os.Stderr)
	if err := run(context.Background()); err != nil {
		slog.Error("fatal", logging.Err(err))
		os.Exit(1)
	}
}

// setupLogging installs the process logger. An unknown level logs at info, as it
// always has, but says so: kit would refuse it, and a typo in a logging knob is
// no reason to keep the music off.
func setupLogging(level string, w io.Writer) {
	opts := logging.Options{Level: level, LevelVar: "BACKEND_LOG_LEVEL", Writer: w}
	if _, err := logging.Setup(opts); err != nil {
		opts.Level = ""
		_, _ = logging.Setup(opts) // the empty level is info, never an error
		slog.Warn("logging at info", logging.Err(err))
	}
}

// newServer is split out of run so the timeouts stay assertable: kit's, which
// bound the headers and idle connections and nothing else (see the test).
func newServer(addr string, h http.Handler) *http.Server { return httpx.NewServer(addr, h) }

func run(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	// Directories hold database and media files and have no reason to be world-readable.
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o750); err != nil {
		return fmt.Errorf("mkdir db dir: %w", err)
	}
	if err := os.MkdirAll(cfg.MediaDir, 0o750); err != nil {
		return fmt.Errorf("mkdir media dir: %w", err)
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	defer func() { _ = st.Close() }()

	var authr *auth.Authenticator
	if cfg.AuthMode == config.AuthModeOIDC {
		authr, err = auth.NewAuthenticator(ctx, cfg.OIDC)
		if err != nil {
			return fmt.Errorf("oidc init: %w", err)
		}
	}

	srv := newServer(cfg.ListenAddr, httpapi.NewWithAuth(cfg, st, web.Embedded(), authr))
	slog.Info("music listening", "addr", cfg.ListenAddr, "auth", string(cfg.AuthMode), "version", version.String())
	// A listen failure (port in use) comes back at once, so the process exits
	// non-zero and crash-loops instead of lingering with no listener.
	if err := httpx.Serve(ctx, srv, shutdownTimeout); err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	slog.Info("stopped")
	return nil
}
