package handler

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/nextmap-io/as-stats/internal/api/middleware"
	"github.com/nextmap-io/as-stats/internal/config"
	"golang.org/x/oauth2"
)

// AuthHandler handles OIDC authentication endpoints.
type AuthHandler struct {
	cfg      *config.APIConfig
	sessions *middleware.SessionStore
	logins   *loginSealer
	provider *oidc.Provider
	oauth2   *oauth2.Config
	verifier *oidc.IDTokenVerifier
}

// loginTTL bounds how long a login started with /auth/login may take.
const loginTTL = 5 * time.Minute

// loginCookieName carries a pending login (state, PKCE verifier, nonce),
// sealed with a per-process AES-GCM key. Nothing is kept on the server for a
// login in flight, so /auth/login (unauthenticated) cannot fill a table, and
// the callback only completes in the browser that started the login.
const loginCookieName = "as_stats_login"

// loginCookiePath scopes the cookie to the auth endpoints.
const loginCookiePath = "/auth/"

// pendingLogin is what the login cookie holds.
type pendingLogin struct {
	State    string `json:"s"`
	Verifier string `json:"v"`
	Nonce    string `json:"n"`
	Expires  int64  `json:"e"`
}

// loginSealer seals and opens login cookies. The key lives only in this
// process: a restart invalidates logins in flight (the user starts again).
type loginSealer struct {
	aead cipher.AEAD
}

var loginCookieAAD = []byte("as-stats login v1")

func newLoginSealer() (*loginSealer, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &loginSealer{aead: aead}, nil
}

func (l *loginSealer) seal(p pendingLogin) (string, error) {
	plain, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, l.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(l.aead.Seal(nonce, nonce, plain, loginCookieAAD)), nil
}

// open returns the pending login in a cookie value, or false when it was not
// sealed by this process, was altered, or has expired.
func (l *loginSealer) open(value string, now time.Time) (pendingLogin, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(raw) < l.aead.NonceSize() {
		return pendingLogin{}, false
	}
	plain, err := l.aead.Open(nil, raw[:l.aead.NonceSize()], raw[l.aead.NonceSize():], loginCookieAAD)
	if err != nil {
		return pendingLogin{}, false
	}
	var p pendingLogin
	if err := json.Unmarshal(plain, &p); err != nil || p.State == "" || p.Verifier == "" || p.Nonce == "" {
		return pendingLogin{}, false
	}
	if now.Unix() > p.Expires {
		return pendingLogin{}, false
	}
	return p, true
}

func setLoginCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     loginCookieName,
		Value:    value,
		Path:     loginCookiePath,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		// Lax, not Strict: the callback is a top-level navigation coming
		// back from the identity provider, which Strict would strip.
		SameSite: http.SameSiteLaxMode,
	})
}

// NewAuthHandler creates a new AuthHandler.
// If OIDC is enabled, it discovers the provider's configuration.
func NewAuthHandler(cfg *config.APIConfig, sessions *middleware.SessionStore) *AuthHandler {
	logins, err := newLoginSealer()
	if err != nil {
		log.Fatalf("auth: login cookie key: %v", err)
	}
	h := &AuthHandler{cfg: cfg, sessions: sessions, logins: logins}

	if cfg.AuthEnabled && cfg.OIDCIssuer != "" {
		provider, err := oidc.NewProvider(context.Background(), cfg.OIDCIssuer)
		if err != nil {
			log.Printf("WARNING: failed to discover OIDC provider at %s: %v", cfg.OIDCIssuer, err)
			return h
		}

		h.provider = provider
		h.verifier = provider.Verifier(&oidc.Config{ClientID: cfg.OIDCClientID})
		h.oauth2 = &oauth2.Config{
			ClientID:     cfg.OIDCClientID,
			ClientSecret: cfg.OIDCSecret,
			RedirectURL:  cfg.OIDCRedirect,
			Endpoint:     provider.Endpoint(),
			Scopes:       cfg.OIDCScopes,
		}

		log.Printf("OIDC provider configured: %s", cfg.OIDCIssuer)
	}

	return h
}

// Login redirects to the OIDC provider's authorization endpoint.
// Uses Authorization Code Flow with PKCE.
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	if h.oauth2 == nil {
		writeError(w, http.StatusServiceUnavailable, "OIDC not configured")
		return
	}

	// Generate state (CSRF protection for OAuth flow)
	state, err := randomString(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate state")
		return
	}

	// Generate PKCE code verifier + challenge
	codeVerifier, err := randomString(64)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate code verifier")
		return
	}
	codeChallenge := computeS256Challenge(codeVerifier)

	nonce, err := randomString(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate nonce")
		return
	}

	sealed, err := h.logins.seal(pendingLogin{
		State:    state,
		Verifier: codeVerifier,
		Nonce:    nonce,
		Expires:  time.Now().Add(loginTTL).Unix(),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to start login")
		return
	}
	setLoginCookie(w, sealed, int(loginTTL.Seconds()))

	// Build authorization URL with PKCE and a nonce bound to the ID token.
	authURL := h.oauth2.AuthCodeURL(state,
		oauth2.SetAuthURLParam("code_challenge", codeChallenge),
		oauth2.SetAuthURLParam("code_challenge_method", "S256"),
		oidc.Nonce(nonce),
	)

	http.Redirect(w, r, authURL, http.StatusFound)
}

// Callback handles the OIDC callback after user authentication.
func (h *AuthHandler) Callback(w http.ResponseWriter, r *http.Request) {
	if h.oauth2 == nil {
		writeError(w, http.StatusServiceUnavailable, "OIDC not configured")
		return
	}

	// Check for error from provider
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		desc := r.URL.Query().Get("error_description")
		log.Printf("OIDC error: %s - %s", errParam, desc)
		writeError(w, http.StatusBadRequest, "authentication failed")
		return
	}

	// Validate state parameter (CSRF protection)
	state := r.URL.Query().Get("state")
	if state == "" {
		writeError(w, http.StatusBadRequest, "missing state parameter")
		return
	}
	// The login must have been started by this browser: its sealed cookie
	// carries the state, PKCE verifier and nonce. It is single use.
	cookie, err := r.Cookie(loginCookieName)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid or expired state")
		return
	}
	setLoginCookie(w, "", -1)
	pending, ok := h.logins.open(cookie.Value, time.Now())
	if !ok || subtle.ConstantTimeCompare([]byte(pending.State), []byte(state)) != 1 {
		writeError(w, http.StatusBadRequest, "invalid or expired state")
		return
	}
	codeVerifier := pending.Verifier

	// Exchange authorization code for tokens (with PKCE verifier)
	code := r.URL.Query().Get("code")
	if code == "" {
		writeError(w, http.StatusBadRequest, "missing authorization code")
		return
	}

	token, err := h.oauth2.Exchange(r.Context(), code,
		oauth2.SetAuthURLParam("code_verifier", codeVerifier),
	)
	if err != nil {
		log.Printf("OIDC token exchange error: %v", err)
		writeError(w, http.StatusBadRequest, "token exchange failed")
		return
	}

	// Extract and verify ID token
	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok {
		writeError(w, http.StatusBadRequest, "missing ID token")
		return
	}

	idToken, err := h.verifier.Verify(r.Context(), rawIDToken)
	if err != nil {
		log.Printf("OIDC ID token verification error: %v", err)
		writeError(w, http.StatusBadRequest, "invalid ID token")
		return
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(pending.Nonce)) != 1 {
		log.Printf("OIDC ID token nonce mismatch")
		writeError(w, http.StatusBadRequest, "invalid ID token")
		return
	}

	// Extract claims
	var claims struct {
		Sub    string   `json:"sub"`
		Name   string   `json:"name"`
		Email  string   `json:"email"`
		Groups []string `json:"groups"`
		Roles  []string `json:"roles"`
	}
	if err := idToken.Claims(&claims); err != nil {
		log.Printf("OIDC claims extraction error: %v", err)
		writeError(w, http.StatusBadRequest, "failed to extract claims")
		return
	}

	// Map roles from claims. The "admin" role is granted only when the user
	// has the Azure AD App Role "Admin.All" in their `roles` (or `groups`)
	// claim. Anything else is mapped to "viewer".
	role := "viewer"
	for _, g := range append(claims.Groups, claims.Roles...) {
		if g == "Admin.All" {
			role = "admin"
			break
		}
	}

	user := middleware.UserInfo{
		Sub:    claims.Sub,
		Name:   claims.Name,
		Email:  claims.Email,
		Groups: claims.Groups,
		Role:   role,
	}

	h.createSession(w, user)

	// Redirect to frontend
	http.Redirect(w, r, "/", http.StatusFound)
}

// Logout clears the user session.
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("as_stats_session")
	if err == nil {
		h.sessions.Delete(cookie.Value)
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "as_stats_session",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})

	writeJSON(w, http.StatusOK, Response{Data: map[string]string{"status": "logged out"}})
}

// Me returns the current authenticated user.
func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	writeJSON(w, http.StatusOK, Response{Data: user})
}

func (h *AuthHandler) createSession(w http.ResponseWriter, user middleware.UserInfo) {
	sessionID := middleware.GenerateSessionID()
	h.sessions.Set(sessionID, user, 24*time.Hour)

	http.SetCookie(w, &http.Cookie{
		Name:     "as_stats_session",
		Value:    sessionID,
		Path:     "/",
		MaxAge:   86400,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
}

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func computeS256Challenge(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}
