# phronesis — distribution & packaging

This directory documents how phronesis is built, tested, and released.
Derived directly from `.manifold/dist-packaging.md` (constraints) and
`.manifold/dist-packaging.json` (structure).

## Quick start

```bash
# Local dev (no frontend build needed — stub FS is served)
make test                    # Runs ./... under -race, <30s on fresh clone
make lint                    # go vet + staticcheck (staticcheck pinned via go.mod)

# Production build (embeds the real Svelte UI)
make build                   # -> ./phronesis with -tags=prod
./phronesis --version        # -> phronesis version=... commit=... buildTime=... go=go1.24.5

# All-channel release: automatic. Merge Conventional Commits to main;
# after ci passes, semantic-release picks the next version and tags it
# (fix: -> patch, feat: -> minor, BREAKING CHANGE -> major), then
# .github/workflows/release.yml publishes every channel.
# Manual fallback (rarely needed): git tag vX.Y.Z && git push origin vX.Y.Z
```

### Versioning (semantic-release)

`.github/workflows/semantic-release.yml` runs after every green `ci` run
on a push to `main`. It reads the commit messages since the last `vX.Y.Z`
tag and pushes the next tag only; it commits nothing back to `main`.

| Commit type | Release |
|-------------|---------|
| `fix:` / `perf:` | patch (`v0.1.0` -> `v0.1.1`) |
| `feat:` | minor (`v0.1.0` -> `v0.2.0`) |
| `BREAKING CHANGE:` footer or `feat!:` | major (`v0.x` -> `v1.0.0`) |
| `build:`, `chore:`, `ci:`, `docs:`, `refactor:`, `style:`, `test:`, merge commits | none |

Dependabot's `build(deps):` commits never cut a release on their own.
Note that semantic-release does not special-case `0.x`: a breaking change
goes straight to `v1.0.0`.

## Makefile surface (7 targets)

| Target | What it does |
|--------|--------------|
| `help` | Prints the auto-extracted target list (this table stays in sync by regex; see RT-6). |
| `build` | Builds `frontend/dist/`, stages `internal/webfs/dist/`, then `go build -tags=prod -trimpath -ldflags=...`. |
| `test` | `go test -race -timeout=90s ./...`. No frontend dependency (dev stub). |
| `lint` | `go vet` + `go tool staticcheck` (staticcheck pinned via `go.mod` tool directive). |
| `release` | Publishes to all 4 channels via goreleaser. `CHANNEL=<name>` scopes to one. |
| `docker` | Local `goreleaser release --snapshot` — builds multi-arch images without publishing. |
| `clean` | Removes `phronesis`, `dist/`, `internal/webfs/dist/`, `frontend/dist/`. |

## Distribution channels

Four channels per release (B1), with independence enforced at the
pipeline level (RT-3 / S4 / TN2):

1. **GitHub Releases** (`SHA256SUMS` + tarballs + `.deb`/`.rpm`) — the
   **atomic root**. If this stage fails, the release is considered
   failed and no downstream publishes attempt.
2. **Docker** (`ghcr.io/dhanesh/phronesis:<tag>` + `:latest`,
   multi-arch manifest) — best-effort mirror.
3. **Homebrew cask** (`brew install --cask dhanesh/tap/phronesis`)
   — the cask downloads the GH tarball and verifies SHA256; never
   rebuilds from source (S2 / RT-4). macOS and Linux, amd64 + arm64.
   Published to the shared tap `dhanesh/homebrew-tap` over SSH
   (`HOMEBREW_TAP_DEPLOY_KEY`); skipped when that secret is unset.
   The binaries are not Apple-signed yet, so on macOS the cask removes
   the quarantine attribute after install (its caveat says so).
4. **Linux packages** (`.deb`, `.rpm`) — built by goreleaser's `nfpm`
   integration and attached to the GH Release.

## Target platforms

Exactly four binaries per release (T1):
`darwin-arm64`, `darwin-amd64`, `linux-amd64`, `linux-arm64`.
Windows is deliberately out of scope for v1.

## Build reproducibility

Two machines building the same tag produce byte-identical binaries (T2).
This is achieved by:
- `-trimpath` — strips local filesystem paths.
- `-ldflags "-s -w"` — strips symbol table + DWARF.
- `-X main.buildTime=<commit time>` — uses `git log -1 --format=%cI`
  against the tag, NOT wall-clock. See RT-2 / TN1.
- `SOURCE_DATE_EPOCH` set from the same commit time.
- Pinned Go version (`go.mod` `go 1.24.5`) — the toolchain itself is the
  last variable.

Verify locally with:
```bash
make build && shasum -a 256 phronesis
git worktree add /tmp/phronesis-verify <tag>
cd /tmp/phronesis-verify && make build && shasum -a 256 phronesis
# Both shasums must match.
```

## Tool pinning

- **staticcheck**: pinned in `go.mod` via the Go 1.24 `tool` directive.
  Invoke with `go tool staticcheck`. Version update:
  `go get -tool honnef.co/go/tools/cmd/staticcheck@<version>`.
- **goreleaser**: pinned by major version in
  `.github/workflows/release.yml` via
  `goreleaser/goreleaser-action@v6` with `version: "~> v2"`. Not
  embedded in `go.mod` because goreleaser's transitive deps would
  force the module's Go floor past 1.24.5, tightening T6 beyond intent.

## Time budgets

| Concern | Budget | Measurement |
|---------|--------|-------------|
| `make test` (local, fresh clone) | p95 ≤ 30s (T5) | `time make test` |
| Full release on CI (`git push --tags` → all channels published) | p95 ≤ 10 min (O5 / RT-7) | GH Actions run summary, trailing 10 releases |

### Test-timeout triplet

Three different timeout values exist in the repo on purpose:

| Location | Timeout | Intent |
|----------|---------|--------|
| `T5` constraint (docs) | 30s | The contract — what we promise p95 will hit on a fresh clone. |
| `Makefile`'s `test` target | 90s | Local flake tolerance. A slow disk or cold module cache should not flake the dev loop. |
| `.github/workflows/ci.yml` | 120s | CI runner variance. Shared runners occasionally take 2–3× local wall-clock. |

The three are intentionally different. The 30s figure is the budget we measure against; the 90s and 120s are operational ceilings that prevent CI flakes from masking real regressions. A test suite that *regularly* breaches 30s locally is a T5 violation even if it fits under 90s — the Makefile timeout is a safety net, not the target.

## Further reading

- [`DECISIONS.md`](DECISIONS.md) — why each choice was made; traces back to constraints and tensions.
- [`RUNBOOK.md`](RUNBOOK.md) — what to do when a release fails.
- [`../../.manifold/dist-packaging.md`](../../.manifold/dist-packaging.md) — raw constraint manifold.
