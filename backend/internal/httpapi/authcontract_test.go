package httpapi

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/trick77/music/internal/auth"
	"github.com/trick77/music/internal/config"
	"github.com/trick77/music/internal/mockoidc"
	"github.com/trick77/music/internal/store"
)

// The sign-in contract, driven over HTTP only, so it holds whatever implements
// the flow underneath.

// tokenEnv is an app whose provider answers every code with an ID token the
// test shapes: a valid one, changed by mutate, signed by sign.
type tokenEnv struct {
	handler http.Handler
	mock    *mockoidc.Server
	issuer  string
	// tokenForm is what the app last posted to the token endpoint.
	tokenForm url.Values
	nonce     string
	mutate    func(claims map[string]any)
	sign      func(claims map[string]any) (string, error)
}

func newTokenEnv(t *testing.T, allowedGroup string) *tokenEnv {
	t.Helper()
	mock := mockoidc.New("")
	e := &tokenEnv{mock: mock, mutate: func(map[string]any) {}, sign: mock.SignIDToken}
	mux := http.NewServeMux()
	mux.Handle("/", mock.Handler())
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("token form: %v", err)
		}
		e.tokenForm = r.PostForm
		claims := map[string]any{
			"iss": e.issuer, "sub": "subject-1", "aud": "music", "nonce": e.nonce,
			"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(),
			"preferred_username": "alice", "email": "alice@example.com", "groups": []string{"music-users"},
		}
		e.mutate(claims)
		raw, err := e.sign(claims)
		if err != nil {
			t.Errorf("sign: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "x", "token_type": "Bearer", "id_token": raw})
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	mock.SetIssuer(ts.URL)
	e.issuer = ts.URL

	cfg := config.Config{
		AuthMode: config.AuthModeOIDC, SessionSecret: "test-session-secret-long",
		OIDC: config.OIDCConfig{
			Issuer: ts.URL, ClientID: "music", ClientSecret: "sekret",
			RedirectURL: "https://music.example.com/api/auth/callback", AllowedGroup: allowedGroup, CookieSecure: true,
		},
	}
	authr, err := auth.NewAuthenticator(t.Context(), cfg.OIDC)
	if err != nil {
		t.Fatalf("NewAuthenticator: %v", err)
	}
	e.handler = NewWithAuth(cfg, nil, studioSPA(), authr)
	return e
}

// login starts a sign-in: the flow cookies and the authorize URL's query.
func (e *tokenEnv) login(t *testing.T) ([]*http.Cookie, url.Values) {
	t.Helper()
	rr := httptest.NewRecorder()
	e.handler.ServeHTTP(rr, httptest.NewRequest("GET", "/api/auth/login", nil))
	if rr.Code != http.StatusFound {
		t.Fatalf("login = %d, want 302", rr.Code)
	}
	loc, err := rr.Result().Location()
	if err != nil {
		t.Fatal(err)
	}
	if got := loc.Scheme + "://" + loc.Host + loc.Path; got != e.issuer+"/authorize" {
		t.Fatalf("login redirects to %q, want the provider's authorize endpoint", got)
	}
	e.nonce = loc.Query().Get("nonce")
	return rr.Result().Cookies(), loc.Query()
}

func (e *tokenEnv) get(target string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", target, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rr := httptest.NewRecorder()
	e.handler.ServeHTTP(rr, req)
	return rr
}

// signIn runs a whole login and returns the callback's response.
func (e *tokenEnv) signIn(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	cookies, q := e.login(t)
	return e.get("/api/auth/callback?code=c&state="+url.QueryEscape(q.Get("state")), cookies)
}

type sessionBody struct {
	Authenticated bool   `json:"authenticated"`
	Username      string `json:"username"`
	AuthMode      string `json:"authMode"`
}

func (e *tokenEnv) session(t *testing.T, cookies []*http.Cookie) sessionBody {
	t.Helper()
	var s sessionBody
	if err := json.Unmarshal(e.get("/api/auth/session", cookies).Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAuthContract_authorizeRequest(t *testing.T) {
	e := newTokenEnv(t, "")
	cookies, q := e.login(t)
	for key, want := range map[string]string{
		"scope": "openid profile email groups", "client_id": "music", "response_type": "code",
		"redirect_uri": "https://music.example.com/api/auth/callback",
	} {
		if got := q.Get(key); got != want {
			t.Errorf("authorize %s = %q, want %q", key, got, want)
		}
	}
	for name, param := range map[string]string{"music_oidc_state": "state", "music_oidc_nonce": "nonce"} {
		c := cookieByName(cookies, name)
		if c == nil || c.Value == "" || c.Value != q.Get(param) {
			t.Fatalf("cookie %s = %+v, want the %s sent to the provider", name, c, param)
		}
	}
	for _, c := range cookies {
		if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
			t.Errorf("flow cookie not hardened: %+v", c)
		}
	}
	again, q2 := e.login(t)
	if q2.Get("state") == q.Get("state") || q2.Get("nonce") == q.Get("nonce") || len(again) != len(cookies) {
		t.Error("a second login reuses state or nonce")
	}
}

func TestAuthContract_sessionCookie(t *testing.T) {
	e := newTokenEnv(t, "music-users")
	rr := e.signIn(t)
	if rr.Code != http.StatusFound || rr.Header().Get("Location") != "/" {
		t.Fatalf("callback = %d to %q, want 302 to /: %s", rr.Code, rr.Header().Get("Location"), rr.Body)
	}
	c := cookieByName(rr.Result().Cookies(), "music_session")
	if c == nil || c.MaxAge != 7*24*3600 || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("session cookie = %+v, want 7 days and hardened", c)
	}
	if s := e.session(t, []*http.Cookie{c}); !s.Authenticated || s.Username != "alice" || s.AuthMode != "oidc" {
		t.Fatalf("session = %+v, want alice signed in", s)
	}
}

// Favorites are keyed on the username, so its fallback must not change: the
// subject, never the email.
func TestAuthContract_usernameFallsBackToTheSubject(t *testing.T) {
	e := newTokenEnv(t, "")
	e.mutate = func(c map[string]any) { delete(c, "preferred_username") }
	if s := e.session(t, e.signIn(t).Result().Cookies()); !s.Authenticated || s.Username != "subject-1" {
		t.Fatalf("session = %+v, want the subject as username", s)
	}
}

func TestAuthContract_allowedGroup(t *testing.T) {
	for _, tc := range []struct {
		name, allowed string
		groups        any
		want          bool
	}{
		{"unset admits a login without groups", "", nil, true},
		{"member", "music-users", []string{"other", "music-users"}, true},
		{"outsider", "music-users", []string{"other"}, false},
		{"no groups", "music-users", nil, false},
		{"another case is another group", "music-users", []string{"Music-Users"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTokenEnv(t, tc.allowed)
			e.mutate = func(c map[string]any) {
				delete(c, "groups")
				if tc.groups != nil {
					c["groups"] = tc.groups
				}
			}
			rr := e.signIn(t)
			// Outside the group is anonymous, not an error.
			if rr.Code != http.StatusFound || rr.Header().Get("Location") != "/" {
				t.Fatalf("callback = %d to %q, want 302 to /", rr.Code, rr.Header().Get("Location"))
			}
			if s := e.session(t, rr.Result().Cookies()); s.Authenticated != tc.want {
				t.Fatalf("authenticated = %v, want %v", s.Authenticated, tc.want)
			}
			if !tc.want {
				// A session from before the login is dropped, not kept.
				if c := cookieByName(rr.Result().Cookies(), "music_session"); c == nil || c.MaxAge >= 0 {
					t.Fatalf("session cookie = %+v, want it cleared", c)
				}
			}
		})
	}
}

func TestAuthContract_badTokensAreRefused(t *testing.T) {
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
		key    *rsa.PrivateKey
	}{
		{name: "expired", mutate: func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() }},
		{name: "another audience", mutate: func(c map[string]any) { c["aud"] = "other-client" }},
		{name: "another issuer", mutate: func(c map[string]any) { c["iss"] = "https://evil.example" }},
		{name: "another nonce", mutate: func(c map[string]any) { c["nonce"] = "replayed" }},
		{name: "no nonce", mutate: func(c map[string]any) { delete(c, "nonce") }},
		{name: "another key", mutate: func(map[string]any) {}, key: otherKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTokenEnv(t, "")
			e.mutate = tc.mutate
			if tc.key != nil {
				e.sign = func(c map[string]any) (string, error) { return mockoidc.SignIDTokenWithKey(tc.key, c) }
			}
			rr := e.signIn(t)
			if e.tokenForm == nil {
				t.Fatal("the code was never exchanged, so the token was not what got refused")
			}
			if rr.Code != http.StatusUnauthorized || rr.Body.String() != `{"error":"authentication failed"}`+"\n" {
				t.Fatalf("callback = %d %q, want 401 authentication failed", rr.Code, rr.Body)
			}
			if cookieByName(rr.Result().Cookies(), "music_session") != nil {
				t.Fatal("a refused token set a session cookie")
			}
		})
	}
}

// A callback that does not belong to this browser's login is a 400 and never
// reaches the provider. The flow cookies are spent once the state matches; a
// forged callback leaves them, or it would end the login under way.
func TestAuthContract_badCallbacksAreRefused(t *testing.T) {
	without := func(cookies []*http.Cookie, name string) []*http.Cookie {
		return slices.DeleteFunc(slices.Clone(cookies), func(c *http.Cookie) bool { return c.Name == name })
	}
	for _, tc := range []struct {
		name    string
		query   func(state string) string
		drop    string
		wantErr string
	}{
		{"another state", func(string) string { return "code=c&state=forged" }, "", "invalid state"},
		{"no state", func(string) string { return "code=c" }, "", "invalid state"},
		{"no state cookie", func(s string) string { return "code=c&state=" + s }, "music_oidc_state", "invalid state"},
		{"empty state on both sides", func(string) string { return "code=c&state=" }, "music_oidc_state", "invalid state"},
		{"no nonce cookie", func(s string) string { return "code=c&state=" + s }, "music_oidc_nonce", "missing nonce"},
		{"no code", func(s string) string { return "state=" + s }, "", "missing code"},
		{"provider refused", func(s string) string { return "error=access_denied&state=" + s }, "", "missing code"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTokenEnv(t, "")
			cookies, q := e.login(t)
			rr := e.get("/api/auth/callback?"+tc.query(q.Get("state")), without(cookies, tc.drop))
			if rr.Code != http.StatusBadRequest || rr.Body.String() != `{"error":"`+tc.wantErr+`"}`+"\n" {
				t.Fatalf("callback = %d %q, want 400 %s", rr.Code, rr.Body, tc.wantErr)
			}
			if e.tokenForm != nil {
				t.Fatal("the code was exchanged")
			}
			for _, c := range cookies {
				got := cookieByName(rr.Result().Cookies(), c.Name)
				if tc.wantErr == "invalid state" {
					if got != nil {
						t.Errorf("flow cookie %s = %+v, want it left alone", c.Name, got)
					}
				} else if got == nil || got.MaxAge >= 0 {
					t.Errorf("flow cookie %s = %+v, want it cleared", c.Name, got)
				}
			}
			if cookieByName(rr.Result().Cookies(), "music_session") != nil {
				t.Fatal("a refused callback touched the session cookie")
			}
		})
	}
}

// The issuer is compared verbatim: some providers keep a trailing slash, and
// normalising it on our side would refuse them.
func TestAuthContract_issuerIsVerbatim(t *testing.T) {
	var issuer string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": issuer, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token",
			"jwks_uri": base + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	}))
	t.Cleanup(ts.Close)
	for _, tc := range []struct {
		configured, discovered string
		wantErr                bool
	}{
		{ts.URL, ts.URL, false},
		{ts.URL + "/", ts.URL + "/", false},
		{ts.URL, ts.URL + "/", true},
		{ts.URL + "/", ts.URL, true},
	} {
		issuer = tc.discovered
		_, err := auth.NewAuthenticator(t.Context(), config.OIDCConfig{Issuer: tc.configured, ClientID: "music"})
		if (err != nil) != tc.wantErr {
			t.Errorf("configured %q, discovered %q: err = %v, want error %v", tc.configured, tc.discovered, err, tc.wantErr)
		}
	}
}

func TestAuthContract_logoutWithoutATargetGoesHome(t *testing.T) {
	e := newTokenEnv(t, "")
	rr := httptest.NewRecorder()
	e.handler.ServeHTTP(rr, httptest.NewRequest("POST", "/api/auth/logout", nil))
	if rr.Code != http.StatusFound || rr.Header().Get("Location") != "/" {
		t.Fatalf("logout = %d to %q, want 302 to /", rr.Code, rr.Header().Get("Location"))
	}
}

// writeRoutes are the mutating /api routes server.go registers, read from its
// source so a new one cannot be forgotten here.
func writeRoutes(t *testing.T) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "server.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		s, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		method, path, ok := strings.Cut(s, " ")
		if ok && strings.HasPrefix(path, "/api/") && slices.Contains([]string{"POST", "PUT", "PATCH", "DELETE"}, method) {
			out = append(out, s)
		}
		return true
	})
	return out
}

// Every write needs the authenticated role. The only exceptions: recording a
// play, public by design, and logout, which only drops the caller's own cookie.
func TestAuthContract_everyWriteNeedsTheRole(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	// Everything configured: an unconfigured feature answers 404 before it looks
	// at the role.
	cfg := config.Config{
		AuthMode: config.AuthModeOIDC, SessionSecret: "test-session-secret-long", MediaDir: t.TempDir(), MaxUploadMB: 1,
		BFLAPIKey: "k", BFLModel: "flux-2-klein-4b", ChatAPIKey: "k", TavilyAPIKey: "k",
		AlignURL: "http://127.0.0.1:1", AlignTimeout: time.Second,
	}
	h := build(cfg, st, studioSPA(), &fakeProvider{}, nil, nil, fakeStudio{}, fakeGenrePrompter{}, fakeDescriptionWriter{})

	signed, err := auth.SignSession(cfg.SessionSecret, auth.Session{Username: "alice", ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	expired, err := auth.SignSession(cfg.SessionSecret, auth.Session{Username: "alice", ExpiresAt: time.Now().Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := auth.SignSession("another-secret", auth.Session{Username: "alice", ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	do := func(route, session string) *httptest.ResponseRecorder {
		method, path, _ := strings.Cut(route, " ")
		path = strings.NewReplacer("{id}", "none", "{songId}", "none").Replace(path)
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		if session != "" {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: session})
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}

	public := []string{"POST /api/songs/{id}/play", "POST /api/auth/logout"}
	routes := writeRoutes(t)
	if len(routes) < 30 {
		t.Fatalf("found %d write routes in server.go, the scan is broken: %v", len(routes), routes)
	}
	for _, route := range routes {
		if slices.Contains(public, route) {
			continue
		}
		for name, session := range map[string]string{"anonymous": "", "expired session": expired, "foreign session": foreign} {
			if rr := do(route, session); rr.Code != http.StatusForbidden {
				t.Errorf("%s, %s = %d %s, want 403", route, name, rr.Code, strings.TrimSpace(rr.Body.String()))
			}
		}
		// The role is what opens it: no such row or a bad body, but never a 403.
		if rr := do(route, signed); rr.Code == http.StatusForbidden {
			t.Errorf("%s, signed in = 403", route)
		}
	}
}
