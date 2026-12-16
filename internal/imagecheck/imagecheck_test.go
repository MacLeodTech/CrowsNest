package imagecheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const d1 = "sha256:1111111111111111111111111111111111111111111111111111111111111111"

func TestDigestAnonymousTokenHandshake(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			w.Write([]byte(`{"token":"tok"}`))
		case r.Method != http.MethodHead || r.URL.Path != "/v2/team/game/manifests/stable":
			http.NotFound(w, r)
		case r.Header.Get("Authorization") != "Bearer tok":
			w.Header().Set("Www-Authenticate", `Bearer realm="`+srv.URL+`/token",service="reg",scope="repository:team/game:pull"`)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			if !strings.Contains(r.Header.Get("Accept"), "image.index") {
				t.Errorf("Accept = %q", r.Header.Get("Accept"))
			}
			w.Header().Set("Docker-Content-Digest", d1)
		}
	}))
	defer srv.Close()
	got, err := (&Client{BaseURL: srv.URL}).Digest(context.Background(), "team/game:stable")
	if err != nil || got != d1 {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestDigestRejectsBadAnswers(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"no digest header": func(w http.ResponseWriter, r *http.Request) {},
		"junk digest":      func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Docker-Content-Digest", "sha256:zz") },
		"not found":        func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) },
		"login needed": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Www-Authenticate", `Basic realm="x"`)
			w.WriteHeader(http.StatusUnauthorized)
		},
	} {
		srv := httptest.NewServer(h)
		if d, err := (&Client{BaseURL: srv.URL}).Digest(context.Background(), "a/b"); err == nil {
			t.Errorf("%s: accepted %q", name, d)
		}
		srv.Close()
	}
}

func TestDigestRefOfADigestNeedsNoLookup(t *testing.T) {
	got, err := (&Client{BaseURL: "http://127.0.0.1:1"}).Digest(context.Background(), "a/b@"+d1)
	if err != nil || got != d1 {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestSplitRepo(t *testing.T) {
	for in, want := range map[string][2]string{
		"lloesche/valheim-server": {"docker.io", "lloesche/valheim-server"},
		"ubuntu":                  {"docker.io", "library/ubuntu"},
		"ghcr.io/o/r":             {"ghcr.io", "o/r"},
		"localhost:5000/x":        {"localhost:5000", "x"},
	} {
		if h, p := splitRepo(in); h != want[0] || p != want[1] {
			t.Errorf("%s -> %s %s", in, h, p)
		}
	}
}

// A registry must not be able to send the panel to an arbitrary address by naming it as its token service.
func TestTokenServiceMustBeOnTheRegistrysSite(t *testing.T) {
	for _, tc := range []struct {
		host, realm string
		ok          bool
	}{
		{"docker.io", "https://auth.docker.io/token", true},
		{"docker.io", "https://evil.example/token", false},
		{"ghcr.io", "https://ghcr.io/token", true},
		{"registry.example.com", "https://auth.example.com/t", true},
		{"registry.example.com", "https://169.254.169.254/t", false},
		{"ghcr.io", "http://ghcr.io/token", false},
	} {
		u, _ := url.Parse(tc.realm)
		if got := tokenHostOK(tc.host, u); got != tc.ok {
			t.Errorf("%s %s = %v", tc.host, tc.realm, got)
		}
	}
}
