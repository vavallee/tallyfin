# Continuous integration

The setup is modelled on [bindery](https://github.com/vavallee/bindery)'s.
Every workflow declares read-only permissions at the top and widens them per
job, pins each action to a commit SHA, and starts each job with
`step-security/harden-runner`, which blocks outbound connections to any host
that is not on that job's allow-list.

Run `make check` before opening a pull request. It runs the same commands as
the gating jobs, except the container ones (`make image container-test`) and
`npm audit`. The web app needs Node 22.12 or later.

CodeQL analyses Go and JavaScript/TypeScript. In `web/`, `npm run dev` serves
the app with its API calls forwarded to a server on port 8080, and `npm run
openapi` regenerates the API types after `openapi.json` changes. `web/go.mod`
keeps the Go tool out of `web/node_modules`.

The database tests are **skipped** unless `TALLYFIN_TEST_DATABASE_URL` holds a
superuser URL of a throwaway PostgreSQL (in CI a missing URL fails them):

```sh
docker run -d --name tallyfin-test-pg -e POSTGRES_PASSWORD=test \
  -e POSTGRES_DB=tallyfin_test -p 127.0.0.1:55432:5432 postgres:18
export TALLYFIN_TEST_DATABASE_URL='postgres://postgres:test@127.0.0.1:55432/tallyfin_test?sslmode=disable'
```

## Jobs

### `ci.yml` (CI)

| Job | Runs on | What it does |
|-----|---------|--------------|
| `lint` | pull requests, `main` | `make go-version-check`, `make ci-scripts` (shellcheck and the tests of `scripts/ci`), then golangci-lint v2.11.4 with `.golangci.yml`, which includes gofmt, go vet, gosec and the architecture rules: `forbidigo` bans `http.DefaultClient`, `http.DefaultTransport`, `http.Get`, `http.Post`, `http.Head` and `http.PostForm` everywhere, and `http.Client`, `http.Transport`, `net.Dialer`, `net.Dial`, `net.DialTimeout`, `tls.Dial` and `tls.DialWithDialer` outside `internal/outbound`; `depguard` limits `internal/domain/...` to the standard library and other domain packages (no `net/http`, `database/sql`, pgx or adapter), and bans `os/exec` outside tests. Then `make lint-rules` runs those rules over `scripts/ci/testdata/lint`, whose marked lines must each produce exactly one finding, so a rule that stops matching fails the job. |
| `validate (Go)` | pull requests | `make cover`: Go tests with coverage, uploaded to Codecov with the `backend` flag. |
| `validate (Go race)` | pull requests | `make test-race`: Go tests under the race detector. |
| `validate (PostgreSQL 16)` | pull requests, `main` | `make test` against PostgreSQL 16, the oldest supported. The other test jobs use PostgreSQL 18. |
| `validate (frontend)` | pull requests, `main` | `make web-check`: the web app's lint (type-aware, with the rules of `web/eslint-rules`), a check that `web/src/api/schema.gen.ts` matches `openapi.json`, the type check, tests with coverage uploaded with the `frontend` flag, the build, and the Go test that reads the built page for inline styles and scripts. |
| `end-to-end` | pull requests, `main` | `make e2e`: the built binary and the fake Jellyfin (`test/e2e/fakejellyfin`), driven by Playwright (`web/e2e`) in the runner's Chrome: setup, adding a server, a play appearing, a stop requested. |
| `test` | `main` | Same as `validate (Go)`. Its upload is the base that pull requests are compared against. |
| `race` | `main` | Same as `validate (Go race)`. |
| `container tests` | pull requests, `main` | `make image container-test`: builds the image, boots `compose.example.yaml` and checks the running container: `/readyz` answers 200, every UID is the configured one (65532 and another), all capability sets are empty, the process cannot gain privileges, only the data volume is writable, and `tallyfin healthcheck` fails with the database stopped. |

`make go-version-check` fails when a workflow's `go-version`, or a Dockerfile's
`golang:` tag, differs from the `toolchain` line in `go.mod`, and when a
`setup-go` step has no `go-version` at all. To change the Go version, change
`go.mod` and every `go-version` in one commit.

### `security.yml` (Security)

Runs on pull requests, on `main`, weekly, and on manual dispatch.

| Job | What it does |
|-----|--------------|
| `Go Vulnerabilities` | `make vuln`: govulncheck at a pinned revision. |
| `Secrets Scan` | Gitleaks over the whole git history, on every event. |
| `Dockerfile Lint` | Hadolint over every Dockerfile; fails on a warning or worse. |
| `Container Scan` | Builds the image, uploads its SBOM (software bill of materials, SPDX from Syft) as the artifact `sbom`, and fails on a high or critical Grype finding that has a fixed version. |
| `Licence Check` | `make licences`: fails when a Go package that is built or tested with has no licence, or one not on the allow-list of GPL-3.0-compatible licences in `scripts/ci/licence-check.sh`. The same for every package of `web/package-lock.json`, by `scripts/ci/npm-licence-check.mjs`. |
| `Frontend Audit` | `npm audit` on the web app's lock file; fails on a high or critical advisory. |
| `Security Summary` | Fails when any scan failed or was cancelled. |
| `Report Scheduled Failure` | Only when the weekly run fails: opens an issue titled "Scheduled security scan failed", or comments on the open one. |

### `fuzz.yml` (Fuzz)

`scripts/ci/fuzz.sh` finds every `Fuzz*` target in the tree and fuzzes each one;
it fails when there is none, or when one does not run. On a pull request that
touches a package with a target (or `go.mod`, `go.sum`, the script or the
workflow) each gets 30 seconds; nightly and on manual dispatch, 10 minutes. A
crash uploads its input as the artifact `crashers`: commit it under that
package's `testdata/fuzz/` with the fix, and `go test` runs it from then on.
Artifacts and logs of this repository are public, so a crash with security
impact is visible once a run finds it. A failed nightly run opens an issue
titled "Scheduled fuzzing failed". Locally: `make fuzz FUZZTIME=30s`.

### Other workflows

| Workflow | Runs on | What it does |
|----------|---------|--------------|
| `integration.yml`, jobs `integration (Jellyfin <line>)` | pull requests, nightly | The client against real servers (roadmap 3.2): the tests of `test/integration/jellyfin`, including the web client in a browser (`docs/fixtures.md`), and the upgrade from 10.11 on the 12.x lines. Ends early when nothing it tests changed. |
| `codeql.yml`, job `Analyze (go)` | pull requests, `main`, weekly | CodeQL static analysis for Go. Findings go to the Security tab. |
| `dependency-review.yml`, job `dependency-review` | pull requests | Fails when the pull request adds a dependency version with a known vulnerability. |
| `scorecard.yml`, job `Scorecard Analysis` | `main`, weekly | OpenSSF Scorecard, published to scorecard.dev and the Security tab. Not run on pull requests. |

Dependabot (`.github/dependabot.yml`) opens weekly grouped pull requests for Go
modules and monthly ones for GitHub Actions, and weekly ones for the images the
Dockerfiles and `compose.example.yaml` name.

## What gates a merge

Mark these status checks as required on `main`:

- `lint`
- `validate (Go)`
- `Security Summary`

Codecov posts `codecov/patch` (70% of changed lines covered) and
`codecov/project/backend` (no drop of more than 1%) once it is activated. Add
them as required checks after they have appeared on a pull request.

No scanner is advisory: none uses `continue-on-error`, `|| true` or a
soft-fail option, and `Security Summary` exits non-zero unless every scanner
job it needs reports `success`. A scanner added to `security.yml` goes into
that job's `needs` and result list, or it is not added.

`validate (Go race)`, `Analyze (go)` and `dependency-review` fail on their own
findings but are not in the required list above; add them there to make them
block.

## Manual prerequisites

1. Enable the repository on [Codecov](https://app.codecov.io/gh/vavallee) and
   install the Codecov GitHub App for it.
2. Copy the repository upload token from Codecov into a repository secret named
   `CODECOV_TOKEN` (Settings → Secrets and variables → Actions). Add the same
   secret under Dependabot secrets if Dependabot pull requests should upload.

Without the secret, the upload step warns and its failure is tolerated. With
the secret, a failed upload fails the job.

## Pins that Dependabot does not update

- golangci-lint: `version:` in `ci.yml`.
- govulncheck: `GOVULNCHECK_VERSION` in the `Makefile`.
- Gitleaks: `GITLEAKS_VERSION` and `GITLEAKS_SHA256` in `security.yml`.
- PostgreSQL service images: the `image:` digests in `ci.yml`.
- Hadolint, Syft and Grype: the versions and checksums in `security.yml`.
- go-licenses: the version in `scripts/ci/licence-check.sh`.
- Go: `toolchain` in `go.mod`, every `go-version` in the workflows and the
  `golang:` tag in the `Dockerfile`.

## Not here yet

| Addition | Add when |
|----------|----------|
| A running-server scan (ZAP baseline) | there is a web interface worth crawling (roadmap M1.12) |
| Image publishing, release build, tag-triggered `test` | the first release |
