package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/trick77/music/internal/config"
	"github.com/trick77/music/internal/store"
)

func testHandler(t *testing.T, mode config.AuthMode) http.Handler {
	t.Helper()
	cfg := config.Config{AuthMode: mode, DevUser: config.DevUserConfig{Username: "dev"}}
	spa := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("SPA")) })
	return New(cfg, nil, spa)
}

// The probes answer the container's own healthcheck only, and readiness follows
// the database.
func TestHealth(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h := New(config.Config{AuthMode: config.AuthModeDev}, st, stubUI{})
	get := func(path, peer string) int {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = peer
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr.Code
	}
	const local, outside = "127.0.0.1:1", "192.0.2.1:1"
	for _, tc := range []struct {
		path, peer string
		want       int
	}{
		{"/healthz", local, 200}, {"/readyz", local, 200},
		{"/healthz", outside, 404}, {"/readyz", outside, 404},
		{"/api/health", local, 404},
	} {
		if got := get(tc.path, tc.peer); got != tc.want {
			t.Errorf("%s from %s = %d, want %d", tc.path, tc.peer, got, tc.want)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if live, ready := get("/healthz", local), get("/readyz", local); live != 200 || ready != 503 {
		t.Errorf("database gone: healthz = %d, readyz = %d, want 200 and 503", live, ready)
	}
}

func TestSession_devIsAuthenticated(t *testing.T) {
	rr := httptest.NewRecorder()
	testHandler(t, config.AuthModeDev).ServeHTTP(rr, httptest.NewRequest("GET", "/api/auth/session", nil))
	var body struct {
		Authenticated bool   `json:"authenticated"`
		Username      string `json:"username"`
	}
	json.NewDecoder(rr.Body).Decode(&body)
	if !body.Authenticated || body.Username != "dev" {
		t.Fatalf("session = %+v, want authenticated dev", body)
	}
}

func TestSession_oidcAnonymousByDefault(t *testing.T) {
	rr := httptest.NewRecorder()
	testHandler(t, config.AuthModeOIDC).ServeHTTP(rr, httptest.NewRequest("GET", "/api/auth/session", nil))
	var body struct {
		Authenticated bool `json:"authenticated"`
	}
	json.NewDecoder(rr.Body).Decode(&body)
	if body.Authenticated {
		t.Fatal("oidc with no session should be anonymous in Phase 1")
	}
}

func TestSession_imageGenEnabledGatedByAuthAndKey(t *testing.T) {
	spa := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("SPA")) })
	get := func(cfg config.Config) string {
		rr := httptest.NewRecorder()
		New(cfg, nil, spa).ServeHTTP(rr, httptest.NewRequest("GET", "/api/auth/session", nil))
		return rr.Body.String()
	}
	// dev (authenticated) + BFL key => true
	dev := config.Config{AuthMode: config.AuthModeDev, DevUser: config.DevUserConfig{Username: "dev"}, BFLAPIKey: "k"}
	if !strings.Contains(get(dev), `"imageGenEnabled":true`) {
		t.Fatalf("dev+key should be true: %s", get(dev))
	}
	// oidc (anonymous) + BFL key => false
	anon := config.Config{AuthMode: config.AuthModeOIDC, BFLAPIKey: "k"}
	if !strings.Contains(get(anon), `"imageGenEnabled":false`) {
		t.Fatalf("anonymous must be false: %s", get(anon))
	}
}

func TestSession_studioEnabledGatedByAuthAndKeys(t *testing.T) {
	spa := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("SPA")) })
	get := func(cfg config.Config) string {
		rr := httptest.NewRecorder()
		New(cfg, nil, spa).ServeHTTP(rr, httptest.NewRequest("GET", "/api/auth/session", nil))
		return rr.Body.String()
	}
	// dev (authenticated) + both chat & tavily keys => true
	dev := config.Config{AuthMode: config.AuthModeDev, DevUser: config.DevUserConfig{Username: "dev"},
		ChatAPIKey: "c", TavilyAPIKey: "t"}
	if !strings.Contains(get(dev), `"studioEnabled":true`) {
		t.Fatalf("dev+keys should be true: %s", get(dev))
	}
	// dev + only chat key => false (search required)
	half := config.Config{AuthMode: config.AuthModeDev, DevUser: config.DevUserConfig{Username: "dev"}, ChatAPIKey: "c"}
	if !strings.Contains(get(half), `"studioEnabled":false`) {
		t.Fatalf("only chat key should be false: %s", get(half))
	}
	// oidc (anonymous) + both keys => false
	anon := config.Config{AuthMode: config.AuthModeOIDC, ChatAPIKey: "c", TavilyAPIKey: "t"}
	if !strings.Contains(get(anon), `"studioEnabled":false`) {
		t.Fatalf("anonymous must be false: %s", get(anon))
	}
}

func TestSPAFallthrough(t *testing.T) {
	rr := httptest.NewRecorder()
	testHandler(t, config.AuthModeDev).ServeHTTP(rr, httptest.NewRequest("GET", "/anything", nil))
	if rr.Body.String() != "SPA" {
		t.Fatalf("non-api path should hit SPA, got %q", rr.Body.String())
	}
}
