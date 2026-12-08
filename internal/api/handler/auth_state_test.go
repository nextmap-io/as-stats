package handler

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/nextmap-io/as-stats/internal/api/middleware"
	"github.com/nextmap-io/as-stats/internal/config"
	"golang.org/x/oauth2"
)

func newTestAuthHandler(t *testing.T) (*AuthHandler, *middleware.SessionStore) {
	t.Helper()
	sessions := middleware.NewSessionStore()
	h := NewAuthHandler(&config.APIConfig{}, sessions)
	h.oauth2 = &oauth2.Config{
		ClientID:    "client",
		RedirectURL: "https://as-stats.example/auth/callback",
		Endpoint: oauth2.Endpoint{
			AuthURL:  "https://idp.example/authorize",
			TokenURL: "https://idp.example/token",
		},
	}
	return h, sessions
}

// login runs /auth/login and returns the authorize URL and the login cookie.
func login(t *testing.T, h *AuthHandler) (*url.URL, *http.Cookie) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.Login(rec, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("login status = %d, want 302", rec.Code)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if loc.Query().Get("state") == "" || loc.Query().Get("nonce") == "" || loc.Query().Get("code_challenge") == "" {
		t.Fatalf("authorize URL lacks state / nonce / code_challenge: %q", loc)
	}
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == loginCookieName {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no login cookie")
	}
	if cookie.SameSite != http.SameSiteLaxMode || !cookie.HttpOnly || !cookie.Secure || cookie.Path != loginCookiePath {
		t.Fatalf("login cookie attributes: %+v", cookie)
	}
	return loc, cookie
}

// Nothing a login hands out authenticates as a session.
func TestLoginStateIsNotASession(t *testing.T) {
	h, sessions := newTestAuthHandler(t)
	loc, cookie := login(t, h)

	protected := middleware.AuthMiddleware(&config.APIConfig{}, sessions, nil)(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))

	for _, id := range []string{loc.Query().Get("state"), cookie.Value} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/alerts", nil)
		req.AddCookie(&http.Cookie{Name: "as_stats_session", Value: id})
		rec := httptest.NewRecorder()
		protected.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("cookie %q: status %d, want 401", id, rec.Code)
		}

		req = httptest.NewRequest(http.MethodGet, "/api/v1/alerts", nil)
		req.Header.Set("Authorization", "Bearer "+id)
		rec = httptest.NewRecorder()
		protected.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("bearer %q: status %d, want 401", id, rec.Code)
		}
	}
}

// Defence in depth: a session without a granted role never authenticates.
func TestSessionWithoutRoleRejected(t *testing.T) {
	sessions := middleware.NewSessionStore()
	sessions.Set("roleless", middleware.UserInfo{Sub: "x"}, time.Minute)
	sessions.Set("viewer", middleware.UserInfo{Sub: "y", Role: "viewer"}, time.Minute)
	protected := middleware.AuthMiddleware(&config.APIConfig{}, sessions, nil)(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))

	for id, want := range map[string]int{"roleless": http.StatusUnauthorized, "viewer": http.StatusOK} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/alerts", nil)
		req.AddCookie(&http.Cookie{Name: "as_stats_session", Value: id})
		rec := httptest.NewRecorder()
		protected.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("session %q: status %d, want %d", id, rec.Code, want)
		}
	}
}

func TestLoginSealer(t *testing.T) {
	a, err := newLoginSealer()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := newLoginSealer()
	now := time.Now()
	p := pendingLogin{State: "s", Verifier: "v", Nonce: "n", Expires: now.Add(loginTTL).Unix()}
	sealed, err := a.seal(p)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := a.open(sealed, now); !ok || got != p {
		t.Fatalf("open = %+v, %v", got, ok)
	}
	if _, ok := a.open(sealed, now.Add(loginTTL+2*time.Second)); ok {
		t.Error("expired login accepted")
	}
	if _, ok := b.open(sealed, now); ok {
		t.Error("login sealed by another process accepted")
	}
	raw, _ := base64.RawURLEncoding.DecodeString(sealed)
	raw[len(raw)-1] ^= 1
	if _, ok := a.open(base64.RawURLEncoding.EncodeToString(raw), now); ok {
		t.Error("altered login accepted")
	}
	for _, junk := range []string{"", "x", "!!!", strings.Repeat("A", 40)} {
		if _, ok := a.open(junk, now); ok {
			t.Errorf("junk %q accepted", junk)
		}
	}
}

// fakeIDP is a minimal OIDC provider: discovery, JWKS, and a token endpoint
// that checks PKCE and returns an ID token carrying the nonce it is told to.
type fakeIDP struct {
	srv       *httptest.Server
	key       *rsa.PrivateKey
	mu        sync.Mutex
	challenge string
	nonce     string
	roles     []string
}

func newFakeIDP(t *testing.T) *fakeIDP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIDP{key: key}
	mux := http.NewServeMux()
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                f.srv.URL,
			"authorization_endpoint":                f.srv.URL + "/authorize",
			"token_endpoint":                        f.srv.URL + "/token",
			"jwks_uri":                              f.srv.URL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"},
		}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		challenge, nonce, roles := f.challenge, f.nonce, f.roles
		f.mu.Unlock()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if r.PostForm.Get("code") != "good-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "at",
			"token_type":   "Bearer",
			"expires_in":   300,
			"id_token":     f.idToken(t, nonce, roles),
		})
	})
	return f
}

func (f *fakeIDP) idToken(t *testing.T, nonce string, roles []string) string {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: f.key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	claims, _ := json.Marshal(map[string]any{
		"iss": f.srv.URL, "sub": "user-1", "aud": "client",
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
		"nonce": nonce, "email": "user@example.org", "roles": roles,
	})
	obj, err := signer.Sign(claims)
	if err != nil {
		t.Fatal(err)
	}
	s, err := obj.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// authorize records what the browser was sent to the IdP with, as a real
// IdP would, and sets the nonce the ID token will carry.
func (f *fakeIDP) authorize(loc *url.URL, nonceOverride string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.challenge = loc.Query().Get("code_challenge")
	f.nonce = loc.Query().Get("nonce")
	if nonceOverride != "" {
		f.nonce = nonceOverride
	}
}

func callback(h *AuthHandler, state, code string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/auth/callback?state="+url.QueryEscape(state)+"&code="+code, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.Callback(rec, req)
	return rec
}

func sessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == "as_stats_session" && c.Value != "" {
			return c
		}
	}
	return nil
}

// The whole login, end to end against a fake provider: the browser that
// started the login completes it; nobody else can, and nothing replays.
func TestOIDCLoginEndToEnd(t *testing.T) {
	idp := newFakeIDP(t)
	sessions := middleware.NewSessionStore()
	h := NewAuthHandler(&config.APIConfig{
		AuthEnabled:  true,
		OIDCIssuer:   idp.srv.URL,
		OIDCClientID: "client",
		OIDCSecret:   "secret",
		OIDCRedirect: "https://as-stats.example/auth/callback",
		OIDCScopes:   []string{"openid", "email"},
	}, sessions)
	if h.oauth2 == nil {
		t.Fatal("provider discovery failed")
	}

	t.Run("happy path, admin role", func(t *testing.T) {
		loc, cookie := login(t, h)
		idp.mu.Lock()
		idp.roles = []string{"Admin.All"}
		idp.mu.Unlock()
		idp.authorize(loc, "")
		rec := callback(h, loc.Query().Get("state"), "good-code", cookie)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
			t.Fatalf("callback = %d %q: %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
		}
		sc := sessionCookie(rec)
		if sc == nil {
			t.Fatal("no session cookie")
		}
		u, ok := sessions.Get(sc.Value)
		if !ok || u.Role != "admin" || u.Sub != "user-1" {
			t.Fatalf("session = %+v, %v", u, ok)
		}
		cleared := false
		for _, c := range rec.Result().Cookies() {
			if c.Name == loginCookieName && c.MaxAge < 0 {
				cleared = true
			}
		}
		if !cleared {
			t.Error("login cookie not cleared by the callback")
		}
	})

	t.Run("viewer by default", func(t *testing.T) {
		loc, cookie := login(t, h)
		idp.mu.Lock()
		idp.roles = nil
		idp.mu.Unlock()
		idp.authorize(loc, "")
		rec := callback(h, loc.Query().Get("state"), "good-code", cookie)
		sc := sessionCookie(rec)
		if sc == nil {
			t.Fatalf("callback = %d: %s", rec.Code, rec.Body.String())
		}
		if u, _ := sessions.Get(sc.Value); u == nil || u.Role != "viewer" {
			t.Fatalf("role = %+v", u)
		}
	})

	t.Run("callback without the login cookie (another browser)", func(t *testing.T) {
		loc, _ := login(t, h)
		idp.authorize(loc, "")
		rec := callback(h, loc.Query().Get("state"), "good-code", nil)
		if rec.Code != http.StatusBadRequest || sessionCookie(rec) != nil {
			t.Fatalf("callback = %d, want 400 and no session", rec.Code)
		}
	})

	t.Run("state from one login, cookie from another", func(t *testing.T) {
		locA, _ := login(t, h)
		locB, cookieB := login(t, h)
		idp.authorize(locB, "")
		rec := callback(h, locA.Query().Get("state"), "good-code", cookieB)
		if rec.Code != http.StatusBadRequest || sessionCookie(rec) != nil {
			t.Fatalf("callback = %d, want 400 and no session", rec.Code)
		}
	})

	t.Run("ID token with another nonce", func(t *testing.T) {
		loc, cookie := login(t, h)
		idp.authorize(loc, "not-the-nonce")
		rec := callback(h, loc.Query().Get("state"), "good-code", cookie)
		if rec.Code != http.StatusBadRequest || sessionCookie(rec) != nil {
			t.Fatalf("callback = %d, want 400 and no session", rec.Code)
		}
	})

	t.Run("bad code", func(t *testing.T) {
		loc, cookie := login(t, h)
		idp.authorize(loc, "")
		rec := callback(h, loc.Query().Get("state"), "bad-code", cookie)
		if rec.Code != http.StatusBadRequest || sessionCookie(rec) != nil {
			t.Fatalf("callback = %d, want 400 and no session", rec.Code)
		}
	})

	t.Run("many logins keep nothing on the server", func(t *testing.T) {
		for i := 0; i < 20000; i++ {
			rec := httptest.NewRecorder()
			h.Login(rec, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
			if rec.Code != http.StatusFound {
				t.Fatalf("login %d: status %d", i, rec.Code)
			}
		}
		// A real login still goes through after the flood.
		loc, cookie := login(t, h)
		idp.authorize(loc, "")
		if rec := callback(h, loc.Query().Get("state"), "good-code", cookie); sessionCookie(rec) == nil {
			t.Fatalf("callback after flood = %d: %s", rec.Code, rec.Body.String())
		}
	})
}
