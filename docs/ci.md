# CI pipelines

Generated from `.github/workflows/` on `main`; the workflow files are the source of truth. Standards: `~/projects/docs/standards/ci-pipelines.md` and `runners.md`.

## Workflows

| File | Triggers | Notes |
|---|---|---|
| `ci.yml` | pull_request (main), workflow_call, workflow_dispatch, schedule | Tests plus the security gate: SAST (gosec here, CodeQL in codeql.yml), SCA (govulncheck and Trivy over go.mod) |
| `codeql.yml` | push (main), pull_request (main), schedule | CodeQL semantic SAST for the Go code (security-extended query suite). |
| `publish.yml` | push (main), workflow_dispatch | Publishes ghcr.io/<owner>/crowsnest and cuts a GitHub Release. |

## Jobs

| Workflow | Job | Runner | Timeout (min) |
|---|---|---|---|
| `ci.yml` | test | hosted (`ubuntu-latest`) | 30 |
| `ci.yml` | browser tests (Playwright) | hosted (`ubuntu-latest`) | 45 |
| `ci.yml` | real Docker (guard + client + a tiny image) | hosted (`ubuntu-latest`) | 30 |
| `ci.yml` | example compose file is valid | hosted (`ubuntu-latest`) | 30 |
| `ci.yml` | quickstart boots on a clean host (init, compose up, doctor) | hosted (`ubuntu-latest`) | 30 |
| `ci.yml` | SAST + SCA (gosec, govulncheck, gitleaks, Trivy fs) | hosted (`ubuntu-latest`) | 30 |
| `ci.yml` | container image scan (Trivy, ${{ matrix.arch }}) | hosted (`ubuntu-latest`) | 45 |
| `codeql.yml` | Analyze (go) | hosted (`ubuntu-latest`) | 30 |
| `publish.yml` | ci | reusable workflow | - |
| `publish.yml` | version | hosted (`ubuntu-latest`) | 5 |
| `publish.yml` | image | hosted (`ubuntu-latest`) | 45 |
| `publish.yml` | release | hosted (`ubuntu-latest`) | 45 |

## Runners

This repository is public: every job runs on GitHub-hosted runners. The homelab pools never run public repositories.

## Rules

- Every action is pinned by commit SHA (version in a comment); Dependabot keeps them current.
- Token permissions are restricted (workflow-level or per job).
- Every job has `timeout-minutes`.
- Every workflow has a `concurrency` group (PR runs cancel when superseded; publishing is never cancelled).

## Release

Merging to `main` runs `publish.yml`: tests gate it, then it tags the next version, pushes the multi-arch images (SBOM, provenance, cosign) and creates the GitHub release. `[skip release]` skips.
