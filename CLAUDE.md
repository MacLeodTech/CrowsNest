# CrowsNest

Self-hosted web panel (Go, one binary) for starting, stopping and watching game-server containers on a home
server. The panel never holds the Docker socket: every Docker call goes through a guard container built from the same
binary and bounded by `policy.yaml`. Design: `docs/threat-model.md`, `docs/modules.md`, `docs/operating.md`.

## Commands

```sh
gofmt -l .                          # must print nothing
go vet ./... && go test -race -count=1 ./...
go build ./...
go test -tags integration -count=1 ./internal/integration     # needs Docker
CI=1 ./e2e/run-docker.sh && node --test e2e/unit/*.test.js    # Playwright UI tests, run in Docker
```

- CI also runs staticcheck, govulncheck, gosec, gitleaks and Trivy; CI only sees pushed branches, so run the first
  line above before committing and the integration/e2e lines before a PR that touches the guard or the web UI.
- Dashboard JS in `internal/web/static/*.js` is checked with `node --check`; templates need unique element ids.
- `config.yaml`, `policy.yaml`, `.env` are local; the `*.example` files are the committed templates.

## Navigating the code

If `.codegraph/` exists, use `codegraph_explore` (or `codegraph explore "<symbols or question>"`) before grep/find
or reading files. If not, use normal search and do not run `codegraph init`. Security-critical packages:
`internal/dockerguard`, `internal/execguard`, `internal/auth`, `internal/vault`, `internal/managed`, `internal/modules`.

## Invariants (do not break)

- **The panel never mounts or reaches the raw Docker socket.** Docker calls go through `dockerguard`/`execguard`;
  a change that widens what the guard allows is a security change and needs a fuzz/regression test.
- **`policy.yaml` is read-only to the panel.** Nothing the dashboard edits may widen it (it can only narrow).
- **A module is data (`module.yaml`), never code,** and cannot exceed the policy. URL installs must be signed by a
  key in `managed.trusted_keys`; keep that out of anything the dashboard writes.
- **Secrets stay out of logs, errors and `config.yaml`:** webhook URLs come from the environment and are redacted;
  secrets at rest are sealed by the vault.
- **Every state-changing route needs the CSRF token, and admin routes sit behind `RequireAdmin`.**
- Keep `docs/threat-model.md` in step with behaviour changes that affect it.

## Workflow

- Branch for work. Commit only when asked. Never push or open a PR until the owner confirms.
- Every bug fix gets a regression test that fails without the fix.
- Ask before adding a dependency.
