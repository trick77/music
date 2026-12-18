package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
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

func TestSetupLogging(t *testing.T) {
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	rfc3339 := regexp.MustCompile(`(?m)^time=\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d+(Z|[+-]\d\d:\d\d) level=`)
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
		if n := strings.Count(out, "\n"); len(rfc3339.FindAllString(out, -1)) != n || n == 0 {
			t.Errorf("level %q: a line without an RFC3339 timestamp:\n%s", tc.level, out)
		}
	}
}
