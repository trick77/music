package auth

import (
	"context"
	"errors"
	"net/http"
	"slices"

	kitauth "github.com/trick77/ship/kit/auth"

	"github.com/trick77/music/internal/config"
)

// flowCookiePrefix names the transient login cookies (music_oidc_state, ...).
const flowCookiePrefix = "music_"

// Why a callback was refused before the provider was asked for anything. Every
// other Callback error is a failed exchange or a token that did not verify.
var (
	ErrInvalidState = errors.New("invalid state")
	ErrMissingCode  = errors.New("missing code")
	ErrMissingNonce = errors.New("missing nonce")
)

// Claims is the subset of the ID token the app cares about.
type Claims struct {
	Username string
	Groups   []string
}

// Authenticator is kit's OIDC flow with music's rules on top: who the user is
// called, and that a login outside the allowed group is a visitor, not an error.
type Authenticator struct {
	oidc         *kitauth.OIDC
	allowedGroup string
}

// NewAuthenticator discovers the provider (a network call to the issuer's
// well-known document).
func NewAuthenticator(ctx context.Context, cfg config.OIDCConfig) (*Authenticator, error) {
	o, err := kitauth.NewOIDC(ctx, kitauth.OIDCConfig{
		// Verbatim: discovery requires the document's issuer to match exactly, and
		// some issuers keep a trailing slash.
		Issuer: cfg.Issuer, ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, RedirectURL: cfg.RedirectURL,
		Scopes:       []string{"openid", "profile", "email", "groups"},
		CookiePrefix: flowCookiePrefix,
		Secure:       cfg.CookieSecure,
		// Group stays empty: kit compares it case-insensitively, which would let
		// more logins in than the exact match in GrantsAccess.
	})
	if err != nil {
		return nil, err
	}
	return &Authenticator{oidc: o, allowedGroup: cfg.AllowedGroup}, nil
}

// Start redirects to the provider, the login's state, nonce and PKCE verifier
// in short-lived cookies.
func (a *Authenticator) Start(w http.ResponseWriter, r *http.Request) { a.oidc.Start(w, r) }

// Callback checks the provider's answer and returns the identity. It clears the
// flow cookies once the state matches, whatever the outcome, so call it before
// writing any header.
func (a *Authenticator) Callback(w http.ResponseWriter, r *http.Request) (Claims, error) {
	nonce, nonceErr := r.Cookie(flowCookiePrefix + "oidc_nonce")
	if q := r.URL.Query(); q.Get("code") == "" && q.Get("error") == "" {
		// kit would post the empty code to the provider; to it, an answer without
		// a code is a refusal.
		q.Set("error", "missing code")
		r = r.Clone(r.Context())
		r.URL.RawQuery = q.Encode()
	}
	c, err := a.oidc.Callback(w, r)
	switch {
	case errors.Is(err, kitauth.ErrInvalidState):
		return Claims{}, ErrInvalidState
	case errors.Is(err, kitauth.ErrProviderDenied):
		return Claims{}, ErrMissingCode
	case errors.Is(err, kitauth.ErrInvalidNonce) && (nonceErr != nil || nonce.Value == ""):
		return Claims{}, ErrMissingNonce
	case err != nil:
		return Claims{}, err
	}
	// Not kit's Username(), which prefers the email over the subject: favorites
	// are stored under this name.
	username := c.PreferredUsername
	if username == "" {
		username = c.Subject
	}
	return Claims{Username: username, Groups: c.Groups}, nil
}

// GrantsAccess reports whether these claims earn the full-access role. When the
// allowed group is unset, any valid login is full-access; otherwise membership
// in that group is required. A login that does not qualify is treated exactly
// like an anonymous visitor (read-only).
func (a *Authenticator) GrantsAccess(c Claims) bool {
	return a.allowedGroup == "" || slices.Contains(c.Groups, a.allowedGroup)
}
