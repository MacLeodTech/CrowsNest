// Package imagecheck asks a container registry which image a tag points to now, without pulling anything. The
// panel uses it to tell the admin that a newer build of a game's image exists; it never reaches the Docker engine.
//
// It makes one HEAD request for the tag's manifest (after the registry's token handshake, when it wants one) and
// reads the Docker-Content-Digest header. Only the host in the image reference is contacted, plus the token
// service that host names, and that one only over https and only when it is the same site (or Docker Hub's own).
package imagecheck

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/macleodtech/crowsnest/internal/dockerguard"
)

const maxBody = 64 << 10

// accept lists the manifest types a registry may answer with. The multi-platform index is first because its
// digest is the one `docker pull` records in RepoDigests.
const accept = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"

var digestRe = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// Client looks tags up. The zero value works.
type Client struct {
	HTTP *http.Client
	// BaseURL, when set, replaces https://<registry> (tests point it at a fake registry).
	BaseURL string
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// Digest returns the digest the tag in ref ("repo:tag", tag defaulting to latest) points to in its registry.
func (c *Client) Digest(ctx context.Context, ref string) (string, error) {
	repo, tag, dig, err := dockerguard.ParseImageRef(ref)
	if err != nil {
		return "", err
	}
	if dig != "" {
		return dig, nil
	}
	if tag == "" {
		tag = "latest"
	}
	host, path := splitRepo(repo)
	base := c.BaseURL
	if base == "" {
		base = "https://" + registryHost(host)
	}
	u := base + "/v2/" + path + "/manifests/" + url.PathEscape(tag)
	token := ""
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, u, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("Accept", accept)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := c.http().Do(req)
		if err != nil {
			return "", fmt.Errorf("registry %s: %w", host, err)
		}
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusOK:
			d := resp.Header.Get("Docker-Content-Digest")
			if !digestRe.MatchString(d) {
				return "", fmt.Errorf("registry %s sent no usable digest for %s:%s", host, path, tag)
			}
			return d, nil
		case resp.StatusCode == http.StatusUnauthorized && token == "":
			token, err = c.token(ctx, host, resp.Header.Get("Www-Authenticate"))
			if err != nil {
				return "", err
			}
		default:
			return "", fmt.Errorf("registry %s: %s for %s:%s", host, resp.Status, path, tag)
		}
	}
	return "", fmt.Errorf("registry %s refused the token", host)
}

// splitRepo turns "thijsvanloef/palworld-server-docker" or "ghcr.io/o/r" into the registry name and the path.
func splitRepo(repo string) (host, path string) {
	first, rest, ok := strings.Cut(repo, "/")
	if ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return first, rest
	}
	host, path = "docker.io", repo
	if !strings.Contains(path, "/") {
		path = "library/" + path
	}
	return host, path
}

func registryHost(host string) string {
	if host == "docker.io" || host == "index.docker.io" {
		return "registry-1.docker.io"
	}
	return host
}

var paramRe = regexp.MustCompile(`(\w+)="([^"]*)"`)

// token performs the anonymous bearer handshake a registry asks for in its Www-Authenticate challenge.
func (c *Client) token(ctx context.Context, host, challenge string) (string, error) {
	if !strings.HasPrefix(strings.ToLower(challenge), "bearer ") {
		return "", fmt.Errorf("registry %s needs a login (only public images can be checked)", host)
	}
	params := map[string]string{}
	for _, m := range paramRe.FindAllStringSubmatch(challenge, -1) {
		params[strings.ToLower(m[1])] = m[2]
	}
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Host == "" {
		return "", fmt.Errorf("registry %s sent an unusable token address", host)
	}
	if c.BaseURL == "" && !tokenHostOK(host, realm) {
		return "", fmt.Errorf("registry %s named a token service on another site (%s); not followed", host, realm.Hostname())
	}
	q := realm.Query()
	if s := params["service"]; s != "" {
		q.Set("service", s)
	}
	if s := params["scope"]; s != "" {
		q.Set("scope", s)
	}
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return "", fmt.Errorf("registry %s token: %w", host, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("registry %s token: %s", host, resp.Status)
	}
	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := decodeLimited(resp.Body, &body); err != nil {
		return "", fmt.Errorf("registry %s token: %w", host, err)
	}
	t := body.Token
	if t == "" {
		t = body.AccessToken
	}
	if t == "" {
		return "", errors.New("registry sent an empty token")
	}
	return t, nil
}

// tokenHostOK allows the token service only over https and only on the registry's own site (ghcr.io -> ghcr.io,
// a.example.com -> auth.example.com), or Docker Hub's auth host for Docker Hub.
func tokenHostOK(host string, realm *url.URL) bool {
	if realm.Scheme != "https" {
		return false
	}
	rh := realm.Hostname()
	if registryHost(host) == "registry-1.docker.io" {
		return rh == "auth.docker.io"
	}
	return site(rh) == site(strings.Split(host, ":")[0])
}

// site is the last two labels of a host name: a rough registrable domain, enough to keep a token request on the
// registry's own site.
func site(h string) string {
	p := strings.Split(h, ".")
	if len(p) <= 2 {
		return h
	}
	return strings.Join(p[len(p)-2:], ".")
}
