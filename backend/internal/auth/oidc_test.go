package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/trick77/music/internal/config"
	"github.com/trick77/music/internal/mockoidc"
)

// The whole sign-in contract is tested over HTTP in httpapi; this covers what
// this package adds to kit's flow, against the mock provider.

func newTestAuth(t *testing.T, allowedGroup string) (*Authenticator, *mockoidc.Server) {
	t.Helper()
	mock := mockoidc.New("")
	ts := httptest.NewServer(mock.Handler())
	t.Cleanup(ts.Close)
	mock.SetIssuer(ts.URL)
	a, err := NewAuthenticator(t.Context(), config.OIDCConfig{
		Issuer: ts.URL, ClientID: "music", ClientSecret: "sekret",
		RedirectURL: "http://localhost:8080/api/auth/callback", AllowedGroup: allowedGroup,
	})
	if err != nil {
		t.Fatalf("NewAuthenticator: %v", err)
	}
	return a, mock
}

// login walks the provider's authorize endpoint as a browser would: the callback
// query it redirects to, and the flow cookies.
func login(t *testing.T, a *Authenticator) (string, []*http.Cookie) {
	t.Helper()
	rr := httptest.NewRecorder()
	a.Start(rr, httptest.NewRequest("GET", "/api/auth/login", nil))
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(rr.Header().Get("Location"))
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	defer resp.Body.Close()
	loc, err := resp.Location()
	if err != nil {
		t.Fatalf("authorize redirect: %v", err)
	}
	return loc.RawQuery, rr.Result().Cookies()
}

func callback(a *Authenticator, query string, cookies []*http.Cookie) (Claims, error) {
	req := httptest.NewRequest("GET", "/api/auth/callback?"+query, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return a.Callback(httptest.NewRecorder(), req)
}

func TestCallback_returnsClaims(t *testing.T) {
	a, mock := newTestAuth(t, "")
	mock.Username = "alice"
	mock.Groups = []string{"music-users", "admins"}
	query, cookies := login(t, a)
	c, err := callback(a, query, cookies)
	if err != nil || c.Username != "alice" || !slices.Equal(c.Groups, mock.Groups) {
		t.Fatalf("Callback = %+v, %v", c, err)
	}
}

// The mock provider refuses a code without the verifier its login announced, as a
// real one does: a verifier lost between Start and Callback fails here.
func TestCallback_provesTheCodeWithPKCE(t *testing.T) {
	a, _ := newTestAuth(t, "")
	query, cookies := login(t, a)
	for _, c := range cookies {
		if c.Name == "music_oidc_pkce" {
			c.Value = "another-verifier"
		}
	}
	if _, err := callback(a, query, cookies); err == nil {
		t.Fatal("a code was exchanged under another verifier")
	}
}

func TestCallback_refusals(t *testing.T) {
	a, _ := newTestAuth(t, "")
	query, cookies := login(t, a)
	state := cookies[slices.IndexFunc(cookies, func(c *http.Cookie) bool { return c.Name == "music_oidc_state" })].Value
	noNonce := slices.DeleteFunc(slices.Clone(cookies), func(c *http.Cookie) bool { return c.Name == "music_oidc_nonce" })
	for _, tc := range []struct {
		name, query string
		cookies     []*http.Cookie
		want        error
	}{
		{"no cookies", query, nil, ErrInvalidState},
		{"no code", "state=" + state, cookies, ErrMissingCode},
		{"refused by the provider", "error=access_denied&state=" + state, cookies, ErrMissingCode},
		{"no nonce", query, noNonce, ErrMissingNonce},
	} {
		if c, err := callback(a, tc.query, tc.cookies); !errors.Is(err, tc.want) || c.Username != "" {
			t.Errorf("%s: %+v, %v, want %v", tc.name, c, err, tc.want)
		}
	}
}

func TestGrantsAccess_groupGating(t *testing.T) {
	for _, tc := range []struct {
		allowed string
		groups  []string
		want    bool
	}{
		{"", nil, true},
		{"music-users", []string{"other", "music-users"}, true},
		{"music-users", []string{"other"}, false},
		{"music-users", []string{"MUSIC-USERS"}, false},
		{"music-users", nil, false},
	} {
		a := &Authenticator{allowedGroup: tc.allowed}
		if got := a.GrantsAccess(Claims{Username: "x", Groups: tc.groups}); got != tc.want {
			t.Errorf("allowed %q, groups %v = %v, want %v", tc.allowed, tc.groups, got, tc.want)
		}
	}
}

func TestNewAuthenticator_unreachableProvider(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(ts.Close)
	if _, err := NewAuthenticator(t.Context(), config.OIDCConfig{Issuer: ts.URL}); err == nil {
		t.Fatal("no error without a discovery document")
	}
}
