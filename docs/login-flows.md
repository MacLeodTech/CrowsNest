# Login flows: crowsnest

CrowsNest signs admins in with a passphrase (optional TOTP or a passkey), with Google or another OpenID Connect provider, or with Edge SSO. See [accounts.md](accounts.md) for users and roles.

| Flow | What it is here |
|---|---|
| Password | Username and passphrase (bcrypt, cost 12, upgraded at sign-in), throttled per address and per user. |
| TOTP | Optional per user: authenticator app (TOTP), or a passkey (WebAuthn). The second step is `POST /login/mfa`; passkeys use `/login/passkey/*`. |
| OpenID Connect | The app is its own OIDC client. Routes: `GET /auth/oidc/{id}/start`, `GET /auth/oidc/{id}/callback`. |
| **Edge SSO** | The front door signs the person in and hands the app a signed Google ID token. Route: `GET /auth/edge`. |

## The flows

### Password
```mermaid
sequenceDiagram
    participant B as Browser
    participant A as crowsnest
    B->>A: sign-in form (username + password)
    A->>A: verify hash, check rate limit
    A-->>B: session cookie
```

### Password + TOTP
```mermaid
sequenceDiagram
    participant B as Browser
    participant A as crowsnest
    B->>A: username + password
    A-->>B: ask for the 6-digit code
    B->>A: code (or recovery code)
    A->>A: verify against the stored secret
    A-->>B: session cookie
```

### OpenID Connect (the app's own client)
```mermaid
sequenceDiagram
    participant B as Browser
    participant A as crowsnest
    participant P as Provider (Google, Entra, ...)
    B->>A: GET /auth/oidc/{id}/start
    A-->>B: redirect to provider (state, nonce, PKCE)
    B->>P: sign in
    P-->>B: redirect back with a code
    B->>A: GET /auth/oidc/{id}/callback
    A->>P: exchange code (+ PKCE verifier)
    P-->>A: ID token
    A->>A: verify signature, issuer, audience = this app's client id, nonce
    A->>A: apply allow-list / role mapping
    A-->>B: session cookie
```

### Edge SSO (signed in at the front door)
```mermaid
sequenceDiagram
    participant B as Browser
    participant C as Caddy
    participant O as oauth2-proxy
    participant A as crowsnest
    B->>C: GET /auth/edge
    C->>O: forward_auth /oauth2/auth
    alt not signed in
        O-->>C: 401
        C-->>B: redirect to oauth sign-in (Google), then back
    else signed in
        O-->>C: 202 + Authorization: Bearer <Google ID token>
        C->>A: GET /auth/edge + Authorization
    end
    A->>A: peer must be a trusted proxy (TCP address, never a header)
    A->>A: verify signature, issuer, expiry, audience = proxy's client id
    A->>A: apply the same allow-list / role mapping
    A-->>B: session cookie, redirect to the app
```
If the app refuses (not on the list, bad token, untrusted peer) the person lands on the normal sign-in page with a message, and every other method still works.

## Edge SSO

Edge SSO is the name for "the reverse proxy already signed this person in, so do not ask again". It differs from a trusted-header scheme in one way that matters: the app does not believe a header. It receives the provider's **signed ID token** and checks it itself, so a forged request cannot pass as a signed-in person.

What the app checks, in order:

1. The route exists only when the audience is configured (otherwise 404).
2. The TCP peer is a trusted proxy (never `X-Forwarded-For`).
3. The token is signed by the provider's published keys with an asymmetric algorithm (RS256); `alg: none` and HMAC are refused.
4. Issuer, expiry and **audience = the proxy's client id** (not this app's own client id, so a token minted for the app's own login does not work here).
5. The email is verified by the provider and on this app's own allow-list; the role comes from the app's own mapping, never from the proxy.
6. Failures count against the sign-in rate limit and are logged; the person is sent to the normal sign-in page.

It never counts as a fresh or step-up sign-in, and it never replaces the app's other methods.

## Configuration

| Setting | Where |
|---|---|
| OIDC | Google is set up from the dashboard (Settings); other providers via `config.yaml`. Sealed with `CROWSNEST_MASTER_KEY`. |
| Edge SSO audience | `CROWSNEST_EDGE_AUDIENCE` (the proxy's Google client id) |
| Trusted proxies | `server.trusted_proxies` in `config.yaml` |
| Skip the sign-in page | `CROWSNEST_AUTO_EDGE=true`: `/login` from a trusted proxy goes straight to `/auth/edge`. `/login?manual=1` (sign-out) and a refusal (`?error=`) show the page. |
| Who may sign in | The token is verified against the Google provider keys, then resolved like a Google sign-in: the subject must already be linked to a user, or the email on the allow-list. |

The audience is the Google client id used by `oauth2-proxy` (the `oauth` stack). The Caddy side is the `edge_sso` snippet; see `~/docker/docs/edge-sso.md` for the shared spec, including the Caddy route for this app (host: crowsnest.macleodtech.ca).

## Notes

Like Google sign-in, Edge SSO does not ask for the app's own TOTP or passkey: the provider is treated as the second factor (see the sign-in options in [accounts.md](accounts.md)). Leave Edge SSO off if admins must always present the app's own factor.

## Tests

`internal/auth/jwks_test.go` (`TestServeEdge`).
