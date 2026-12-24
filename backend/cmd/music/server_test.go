package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The timeouts come from kit; this pins the ones music depends on, so a kit
// bump that changes them fails here and not on somebody's upload.
//
// ReadHeaderTimeout is the slow-loris bound: with it at zero, a client can open
// a connection, dribble headers forever, and hold a goroutine and a file
// descriptor.
//
// ReadTimeout and WriteTimeout must both stay ZERO, and that is not an
// oversight:
//
//   - ReadTimeout bounds the whole request including the body, and once the
//     body is read the same deadline cancels r.Context(). A legal 50 MB upload
//     (BACKEND_MAX_UPLOAD_MB) would be cut off on an ordinary uplink, and the
//     4 minute studio loop would die at the deadline.
//   - WriteTimeout would truncate the studio endpoint's text/event-stream
//     response.
func TestServerSetsHeaderTimeoutOnly(t *testing.T) {
	srv := newServer(":9999", http.NewServeMux())

	if srv.ReadHeaderTimeout != 10*time.Second {
		t.Errorf("ReadHeaderTimeout = %v, want 10s", srv.ReadHeaderTimeout)
	}
	if srv.IdleTimeout != 120*time.Second {
		t.Errorf("IdleTimeout = %v, want 120s", srv.IdleTimeout)
	}
	if srv.ReadTimeout != 0 {
		t.Errorf("ReadTimeout = %v, want 0: it would cut off large uploads and cancel the studio loop", srv.ReadTimeout)
	}
	if srv.WriteTimeout != 0 {
		t.Errorf("WriteTimeout = %v, want 0: it would truncate the SSE stream", srv.WriteTimeout)
	}
}

func TestRun_takenPortLogsNoStarted(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	dir := t.TempDir()
	t.Setenv("BACKEND_LISTEN_ADDR", taken.Addr().String())
	t.Setenv("BACKEND_AUTH_MODE", "dev")
	t.Setenv("BACKEND_SESSION_SECRET", "test-secret")
	t.Setenv("BACKEND_DB_PATH", filepath.Join(dir, "music.db"))
	t.Setenv("BACKEND_MEDIA_DIR", filepath.Join(dir, "media"))
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	var buf bytes.Buffer
	setupLogging("", &buf)

	if err := run(t.Context()); !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("run = %v, want EADDRINUSE", err)
	}
	if strings.Contains(buf.String(), `"started"`) {
		t.Errorf("logged started without a bound port: %s", buf.String())
	}
}

func TestSetupLogging(t *testing.T) {
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	for _, tc := range []struct {
		level       string
		debug, info bool
		complains   bool
	}{
		{level: "", info: true},
		{level: "info", info: true},
		{level: " DEBUG ", debug: true, info: true},
		{level: "warning"},
		{level: "error"},
		{level: "verbose", info: true, complains: true},
	} {
		var buf bytes.Buffer
		setupLogging(tc.level, &buf)
		slog.Debug("a-debug-line")
		slog.Info("an-info-line")
		slog.Error("an-error-line")
		out := buf.String()
		if got := strings.Contains(out, "a-debug-line"); got != tc.debug {
			t.Errorf("level %q: debug logged = %v", tc.level, got)
		}
		if got := strings.Contains(out, "an-info-line"); got != tc.info {
			t.Errorf("level %q: info logged = %v", tc.level, got)
		}
		if got := strings.Contains(out, "BACKEND_LOG_LEVEL"); got != tc.complains {
			t.Errorf("level %q: complained = %v: %s", tc.level, got, out)
		}
		// Every line is one ECS object, the complaint about the level included.
		for line := range strings.Lines(out) {
			var ecs struct {
				Timestamp time.Time `json:"@timestamp"`
				Level     string    `json:"log.level"`
				Service   string    `json:"service.name"`
			}
			if err := json.Unmarshal([]byte(line), &ecs); err != nil {
				t.Errorf("level %q: %v: %s", tc.level, err, line)
			} else if ecs.Timestamp.IsZero() || ecs.Level == "" || ecs.Service != "music" {
				t.Errorf("level %q: an ECS field is missing: %s", tc.level, line)
			}
		}
	}
}
