package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/trick77/ship/kit/logging"

	"github.com/trick77/music/internal/auth"
	"github.com/trick77/music/internal/config"
)

// sessionTTL is how long a signed session stays valid.
const sessionTTL = 7 * 24 * time.Hour

// authHandlers serves the OIDC Authorization-Code flow. It is only wired when
// an Authenticator is present (oidc mode).
type authHandlers struct {
	cfg    config.Config
	authr  *auth.Authenticator
	secure bool
}

// setSessionCookie writes the hardened session cookie. maxAge<0 clears it.
func (h *authHandlers) setSessionCookie(w http.ResponseWriter, value string, maxAge int) {
	// G124: HttpOnly, Secure and SameSite are all set below. gosec cannot see
	// that h.secure is a bool field rather than a literal.
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124
		Name:     auth.SessionCookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// callback completes a login, applies group gating, and (only for a granted
// login) sets the session cookie.
func (h *authHandlers) callback(w http.ResponseWriter, r *http.Request) {
	claims, err := h.authr.Callback(w, r)
	for _, refused := range []error{auth.ErrInvalidState, auth.ErrMissingCode, auth.ErrMissingNonce} {
		if errors.Is(err, refused) {
			httpError(w, http.StatusBadRequest, refused.Error())
			return
		}
	}
	if err != nil {
		// Warn, not Error: a user abandoning the consent screen or a
		// replayed/expired code also lands here, so this isn't necessarily a
		// server-side fault. redactErr is defence in depth: x/oauth2 doesn't
		// put client_secret in the token-endpoint URL today (it goes in the
		// POST body or a Basic-Auth header), but if some future provider
		// client or a proxied http.Client ever surfaces a URL-bearing error
		// with credentials in its query string or userinfo, this keeps that
		// out of the log.
		slog.Warn("exchange failed", "area", "oidc", logging.Err(redactErr(err)))
		httpError(w, http.StatusUnauthorized, "authentication failed")
		return
	}

	if h.authr.GrantsAccess(claims) {
		token, err := auth.SignSession(h.cfg.SessionSecret, auth.Session{
			Username:  claims.Username,
			ExpiresAt: time.Now().Add(sessionTTL),
		})
		if err != nil {
			serverError(w, "session error", err)
			return
		}
		h.setSessionCookie(w, token, int(sessionTTL.Seconds()))
	} else {
		// Valid login but not in the allowed group: behave exactly like an
		// anonymous visitor — clear any prior session, issue none.
		h.setSessionCookie(w, "", -1)
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

// logout clears the session and returns to the configured post-logout target
// (a trusted env value, never caller-supplied — no open redirect).
func (h *authHandlers) logout(w http.ResponseWriter, r *http.Request) {
	h.setSessionCookie(w, "", -1)
	dest := h.cfg.OIDC.PostLogoutRedirectURL
	if dest == "" {
		dest = "/"
	}
	http.Redirect(w, r, dest, http.StatusFound)
}
