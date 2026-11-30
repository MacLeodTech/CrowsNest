package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func enc(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func signRS256(t *testing.T, key *rsa.PrivateKey, kid, alg string) string {
	t.Helper()
	signing := enc([]byte(`{"alg":"`+alg+`","kid":"`+kid+`"}`)) + "." + enc([]byte(`{"sub":"1"}`))
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return signing + "." + enc(sig)
}

func TestVerifyJWT(t *testing.T) {
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	ek, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	fetches := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches++
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{
			{"kty": "RSA", "kid": "r1", "use": "sig", "n": enc(rk.N.Bytes()), "e": enc(big.NewInt(int64(rk.E)).Bytes())},
			{"kty": "EC", "kid": "e1", "crv": "P-256", "x": enc(ek.X.Bytes()), "y": enc(ek.Y.Bytes())},
		}})
	}))
	defer srv.Close()
	var c jwksCache
	now := time.Unix(1_800_000_000, 0)
	verify := func(tok string) error { return c.verifyJWT(context.Background(), srv.Client(), srv.URL, tok, now) }

	if err := verify(signRS256(t, rk, "r1", "RS256")); err != nil {
		t.Fatalf("good RS256 token: %v", err)
	}
	if err := verify(signRS256(t, other, "r1", "RS256")); err == nil {
		t.Error("a token signed by another key verified")
	}
	if err := verify(signRS256(t, rk, "r1", "none")); err == nil || !strings.Contains(err.Error(), "does not accept") {
		t.Errorf("alg none = %v, want refused", err)
	}
	if err := verify(signRS256(t, rk, "unknown", "RS256")); err == nil {
		t.Error("an unknown kid verified")
	}
	tampered := signRS256(t, rk, "r1", "RS256")
	parts := strings.Split(tampered, ".")
	if err := verify(parts[0] + "." + enc([]byte(`{"sub":"2"}`)) + "." + parts[2]); err == nil {
		t.Error("a tampered payload verified")
	}

	signing := enc([]byte(`{"alg":"ES256","kid":"e1"}`)) + "." + enc([]byte(`{"sub":"1"}`))
	sum := sha256.Sum256([]byte(signing))
	r, s, _ := ecdsa.Sign(rand.Reader, ek, sum[:])
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	if err := verify(signing + "." + enc(sig)); err != nil {
		t.Errorf("good ES256 token: %v", err)
	}
	if fetches > 2 {
		t.Errorf("fetched the key set %d times, want it cached (one refresh for the unknown kid at most)", fetches)
	}
}

// Edge SSO: a Google ID token forwarded by the trusted front door, minted for the front door's client id.
func TestServeEdge(t *testing.T) {
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{
			{"kty": "RSA", "kid": "r1", "use": "sig", "n": enc(rk.N.Bytes()), "e": enc(big.NewInt(int64(rk.E)).Bytes())}}})
	}))
	defer jwks.Close()
	h := newGoogleHarness(t)
	h.g.JWKSURL = jwks.URL
	h.g.EdgeAudience = "proxy-client"
	_, trusted, _ := net.ParseCIDR("192.0.2.0/24")
	h.o.Service.TrustedProxies = []*net.IPNet{trusted}
	token := func(key *rsa.PrivateKey, edit func(map[string]any)) string {
		c := map[string]any{"iss": "https://accounts.google.com", "aud": "proxy-client", "azp": "proxy-client",
			"exp": h.now.Add(time.Hour).Unix(), "iat": h.now.Unix(), "email": "Alex@Example.com", "email_verified": true, "sub": "1234"}
		if edit != nil {
			edit(c)
		}
		hdr := enc([]byte(`{"alg":"RS256","kid":"r1"}`))
		pl, _ := json.Marshal(c)
		signing := hdr + "." + enc(pl)
		sum := sha256.Sum256([]byte(signing))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
		return signing + "." + enc(sig)
	}
	call := func(remote, tok string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, EdgePath, nil)
		req.RemoteAddr = remote
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		h.o.ServeEdge(rec, req)
		return rec
	}
	signedIn := func(rec *httptest.ResponseRecorder) bool {
		for _, c := range rec.Result().Cookies() {
			if c.Value != "" && c.MaxAge >= 0 && !strings.HasPrefix(c.Name, "crowsnest_oauth") {
				return rec.Header().Get("Location") == "/"
			}
		}
		return false
	}
	if rec := call("192.0.2.9:1", token(rk, nil)); !signedIn(rec) {
		t.Fatalf("valid edge token refused: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"untrusted peer":        call("198.51.100.7:1", token(rk, nil)),
		"no token":              call("192.0.2.9:1", ""),
		"wrong signing key":     call("192.0.2.9:1", token(other, nil)),
		"this app's own client": call("192.0.2.9:1", token(rk, func(c map[string]any) { c["aud"], c["azp"] = testClientID, testClientID })),
		"expired":               call("192.0.2.9:1", token(rk, func(c map[string]any) { c["exp"] = h.now.Add(-time.Hour).Unix() })),
		"unverified email":      call("192.0.2.9:1", token(rk, func(c map[string]any) { c["email_verified"] = false })),
		"not on the allowlist":  call("192.0.2.9:1", token(rk, func(c map[string]any) { c["email"], c["sub"] = "mallory@example.com", "9999" })),
		"alg none":              call("192.0.2.9:1", signRS256(t, rk, "r1", "none")),
	} {
		if signedIn(rec) || !strings.HasPrefix(rec.Header().Get("Location"), "/login?error=") {
			t.Errorf("%s: got %d %q", name, rec.Code, rec.Header().Get("Location"))
		}
	}
	h.g.EdgeAudience = ""
	if rec := call("192.0.2.9:1", token(rk, nil)); rec.Code != http.StatusNotFound {
		t.Errorf("edge off: %d, want 404", rec.Code)
	}
}

func TestAutoEdgeFor(t *testing.T) {
	h := newGoogleHarness(t)
	h.g.EdgeAudience = "proxy-client"
	h.g.AutoEdge = true
	_, trusted, _ := net.ParseCIDR("192.0.2.0/24")
	h.o.Service.TrustedProxies = []*net.IPNet{trusted}
	req := func(target, remote string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		r.RemoteAddr = remote
		return r
	}
	for _, tc := range []struct {
		name, target, remote string
		want                 bool
	}{
		{"through the front door", "/login", "192.0.2.5:4000", true},
		{"after sign-out", "/login?manual=1", "192.0.2.5:4000", false},
		{"after a refusal", "/login?error=failed", "192.0.2.5:4000", false},
		{"direct visit", "/login", "198.51.100.7:4000", false},
	} {
		if got := h.o.AutoEdgeFor(req(tc.target, tc.remote)); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
	h.g.AutoEdge = false
	if h.o.AutoEdgeFor(req("/login", "192.0.2.5:4000")) {
		t.Error("auto edge fired while switched off")
	}
	h.g.AutoEdge, h.g.EdgeAudience = true, ""
	if h.o.AutoEdgeFor(req("/login", "192.0.2.5:4000")) {
		t.Error("auto edge fired without an audience")
	}
}
