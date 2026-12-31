# Decisions

Decisions made by the project owner, newest last. Agents re-read this after a
resume or context compaction.

## 2026-11-26

- **Verify, then fix broken features before anything else.** Asked for a check
  of what works, a `verify-phronesis` skill built with verification-skill-forge,
  and fixes for the current feature set before any new work.
  - Done: the login `?next` bug that broke the MCP OAuth flow for signed-out
    users (commit c88c9ca).
  - Open, waiting on the owner's design input: API key requests (no create
    endpoint) and OIDC RBAC (every session is admin; users are never projected).

## 2026-11-27

- **OIDC default role is `viewer`.** A new OIDC user whose claims map to no
  role is projected as `viewer`; admins promote. Group-claim mapping (S8) is
  deferred. Every session's role comes from the projected users row, never a
  hardcoded admin.
- **API keys follow the spec request -> approve flow (TN7).** Signed-in users
  with a users row submit `POST /api/keys/requests` from a small request form;
  the admin approves in the existing Keys panel and sees the plaintext once.
- **API keys work on `/mcp` and the HTTP API alike.** A valid bearer key (or
  OAuth access token) authenticates `/api/*` the same way a session cookie does,
  bounded by the key's scope and workspace.
- **RBAC is enforced on pages.** Every page, workspace-page and media route
  checks the caller's role (`read` / `write`), for sessions and keys alike.
- **Write a comprehensive role catalog** for a wiki that may run in an
  enterprise setup (docs/roles.md): instance, workspace, page-level and
  non-human roles, with a permission matrix and what is implemented today.
- **Open design calls taken unattended (owner: "run with Jev's and the
  advisor's decisions").** Provisional; the owner may revisit.
  - A key never outranks its owner: effective role = min(key scope, owner
    role). (Jev: cap 0.70, confidence 0.55 - low.)
  - OAuth consent step as an SPA page; approve/deny posts back to
    `/oauth/authorize`. (Jev 0.79.)
  - Dynamic client registration stays open only for loopback redirect URIs;
    other redirect URIs need an admin session. (Jev 0.48 vs admin-only 0.47 -
    low confidence; the stricter of the two that keeps local MCP clients
    working.)
  - OAuth access tokens stay limited to `/mcp`; only sessions and API keys
    reach `/api/*`. OAuth token role is capped at the user's role. (Jev 0.37
    "no"; advisor agreed.)
- **Goal: a beta release.** A full-featured wiki, OIDC tested against a real
  Dex IdP, verified working end to end, ready to gather feedback.
- **All local testing happens in Colima.** Docker and Kubernetes (Helm)
  deployment are supported out of the box and tested (Colima's k3s).
- **Beta scope (Jev ranking, rule-bounded, unattended).** Rule: a beta MUST is
  something without which a team cannot do basic wiki work for a week, cannot
  operate it safely, or cannot test the "humans AND agents" promise.
  - In: Dex SSO (browser auth-code + PKCE), Docker Compose + Helm tested in
    Colima, wiki MCP tools (list/read/write/search; Jev 1.76), production
    config guards (1.42, low confidence; cheap safety), page delete/rename
    (1.35, low confidence; cheap), backup/restore docs (1.12).
  - Deferred: search (0.90), history (1.04), group-to-role mapping (0.95),
    audit viewer, comments, CRDT wiring, git sync, feedback link.
- **Implementation calls made unattended (2026-11-27), revisit freely.**
  - Editors may rename and delete pages (no maintainer role yet; roles.md
    lists moving `page.delete` to a maintainer role as a next step).
  - Real-IdP OIDC is selected by `PHRONESIS_OIDC_CLIENT_ID`; the HMAC stub is
    never active alongside it, and `PHRONESIS_ENV=production` (set in the
    image) refuses the stub and the default admin password.
  - Local Kubernetes tests run in a separate Colima profile `phronesis-k8s`
    so the default profile's running containers are untouched; `helm` and
    `kubectl` were installed with Homebrew for this.
  - Sessions stay in memory for the beta (documented: users sign in again
    after a restart).
- **Security scans before publishing (user, 2026-11-27).** "does the ci have
  gitsecrets, semgrep and trivy? also sonarqube scanner? run it locally first
  to fix things before publishing." None were in CI. All now run from one
  script (`scripts/security-scan.sh`, `make security`), locally in Colima
  and in `.github/workflows/security.yml`. Secret scanning uses gitleaks
  (it covers git-secrets' AWS patterns and many more). Jev calls
  (unattended, all confident):
  - Toolchain `go1.26.11` rather than `go1.27.4` (Choice 0.88): smallest
    change that clears 18 reachable stdlib CVEs. `golang.org/x/crypto`
    v0.59 raised the module floor to Go 1.26.
  - CI gate (0.90): fail on any gitleaks leak, any semgrep ERROR, trivy
    HIGH/CRITICAL vulns with a fix, HIGH/CRITICAL misconfig or secrets, and
    any reachable govulncheck vuln; everything else is report-only.
  - SonarQube job driven by `SONAR_TOKEN` + `SONAR_HOST_URL` (SonarQube
    Cloud or self-hosted), skipped with a notice when unset (0.90).
  - Pin every action to a commit SHA, kept current by dependabot's new
    `github-actions` entry with a 7-day cooldown (Noul 0.86).
  - Upgrade Playwright now (0.85): 1.50.0 -> 1.55.1, the smallest release
    fixing GHSA-7mvr-c777-76hp; validated by the full e2e suite.
  - False positives, suppressed inline or by path with a reason: cookies
    with `Secure: requestIsSecure(r)` (0.73), same-origin redirects behind
    `safeNext` (0.79), Dockerfile DS031 on a key *path* (0.84).
  - Rewrite the two super-linear editor regexes (0.77): a collaborator's
    crafted line could stall every viewer's editor.
- **Dependabot PRs and the release pipeline (user, 2026-11-29).** "review and
  merge the dependabot PRs", then "push the fix and migrate to
  homebrew_casks".
  - Merged all 8 Dependabot PRs. Jev gated the Actions majors (Noul
    0.74-0.89). goreleaser-action v7 (0.59, uncertain) was proven by a
    release-job dry run on GitHub instead. #32 (sqlite) was merged with
    `test (darwin-amd64)` red: wall-clock tests unrelated to sqlite
    (Jev "related" 0.15).
  - The dry run found `main`'s release pipeline broken regardless of the
    action version: GoReleaser 2.20 rejects `- cmd:` hooks, snapshot
    versions with `+` are invalid Docker tags, and `goreleaser check`
    fails on the deprecated `brews`. Fixed all three; Homebrew now uses
    `homebrew_casks` (ADR-9 in `docs/dist-packaging/DECISIONS.md`).
  - Unsigned macOS binaries: the cask removes the quarantine attribute in
    a macOS-only postflight step, with a caveat. Jev ranked this first
    (1.45 vs 0.72) at low confidence (0.16); a reasoning pass agreed.
    Provisional: revisit when Apple signing is set up.
- **Homebrew tap: use the existing shared tap (user, 2026-12-02).** "i
  already have a homebrew tap repo being used for my other apps." The cask
  publishes to `dhanesh/homebrew-tap` (`Casks/phronesis.rb`); install is
  `brew install --cask dhanesh/tap/phronesis`. Auth follows the tap's
  existing pattern (mockstar): an SSH deploy key, private half in the
  `HOMEBREW_TAP_DEPLOY_KEY` secret, replacing the planned
  `HOMEBREW_TAP_TOKEN`. A separate deploy key for phronesis (not a copy of
  mockstar's) keeps each publisher revocable on its own.
- **semantic-release picks the version (user, 2026-12-14).** "use semantic
  release for the versioning". After `ci` passes on `main`, semantic-release
  reads the Conventional Commits and pushes the next `vX.Y.Z` tag with the
  built-in token, then calls `release.yml` (ADR-10). Tag-only: no PAT, no
  CHANGELOG commit. Jev 2.28 vs 0.21 (mockstar copy) and 0.20 (non-JS
  tool), confidence 0.27: provisional. Undo: delete
  `.github/workflows/semantic-release.yml` and `.releaserc.json`; hand
  tags still trigger `release.yml`.
- **v0.1.0 release failed; move forward to v0.1.1 (2026-12-14).** The owner
  asked to tag v0.1.0. GoReleaser's `gomod.proxy` built from the module
  proxy's copy of the tag, which lacks the generated frontend, so nothing
  was published. The tag stays: v0.1.0 is already in the Go checksum
  database, so retagging it would break `go` users, and B2 says move
  forward only. The `fix:` commit removing `gomod.proxy` makes
  semantic-release cut v0.1.1.
- **Toolchain go1.26.12 (2026-12-14).** govulncheck on `main` started
  failing on newly published `net/http` vulnerabilities (incl.
  GO-2026-7037) fixed in go1.26.12. Same rule as the go1.26.11 call: the
  smallest patch that clears reachable stdlib CVEs. Folded into PR #57 so
  v0.1.1 ships patched.
- **Merge order and flaky tests (user: "your call", 2026-12-22).** Merge
  #57 first: it carries the go1.26.12 toolchain that every open
  Dependabot PR needs to pass `security`, and its merge should cut
  v0.1.1. Dependabot PRs rebase after it. The two timing tests that
  failed `test (darwin-amd64)` on #57 are made deterministic in #64
  (`test:` type, no release): the audit tests flush by closing the
  drainer instead of sleeping 40ms, and the cache fast-path test keeps
  the best of 5 trials with a 1s budget under `-race`. Undo: revert
  #64; the order is advice only, since merging stays with the user.
- **Merging authorized (user: "merge in the recommended order",
  2026-12-22).** Order run: #57 (14/14 green) then #64 rebased onto it
  (#64 alone failed `security` on the go1.26.11 toolchain #57 fixes),
  then the Dependabot PRs after `@dependabot rebase`.
- **v0.1.1 published from draft; releases no longer drafts (2026-12-22).**
  semantic-release tagged v0.1.1 and GoReleaser pushed the cask, but
  `draft: true` left the release unpublished: nothing flipped it, so the
  cask's URLs 404ed and `brew audit --new` failed on them (and on repo
  "notability", a homebrew/cask-only check). I checked the asset list
  and published the draft; `brew install --cask dhanesh/tap/phronesis`
  then installed 0.1.1 (go1.26.12, commit 214c665) and served the
  embedded UI. Fix: `draft: false` (the smoke gate runs before
  GoReleaser; semantic-release already automates the decision) and
  audit with `--online` instead of `--new` (S5/RT-10 amended). Undo:
  set `draft: true` and add a step that runs
  `gh release edit "$RELEASE_TAG" --draft=false` after the audit.
- **De-flake the remaining tests (user: "de-flake any remaining flaky
  tests", 2026-12-23).** Evidence, not guesses: Go `--- FAIL` lines from
  every failed `ci` run (TestCacheGetIsFastPath and the audit middleware
  tests, fixed in #64, plus TestAppendIsSynchronous), Playwright per-test
  `flaky` outcomes from 67 report artifacts (page-rbac 4x, crdt 2x;
  retries=2 hid them), and a scan for sleep-then-assert and wall-clock
  bounds. One flake was a product bug: the client ignored the
  subscribe-time SSE snapshot once the editor had content, so an edit
  landing between page load and subscription never showed. Fixed as
  `fix(editor)` (cuts a patch release) with a deterministic e2e test that
  fails without it. flake-monitor had measured 0 specs on every run (no
  `actions: read`, no results.json in the artifact, nested suites not
  walked); all three fixed so the 5% alert can fire. Undo: revert the PR.
- **Self-describing CLI + agent setup prompt (user: "open the PR and add
  agent prompt to setup everything plus the mcp", "the startup should have
  the url the user can click", "there should be docs that it asks to
  refer", 2026-12-23).** `-help` lists all 25 `PHRONESIS_*` variables
  from one registry (`internal/app/envhelp.go`); tests fail when the code
  reads a variable the registry lacks or a listed default drifts from
  `LoadConfig`. The server binds before it logs `listening`, and a port in
  use gets a `PHRONESIS_ADDR` hint. The start-up banner (URL, sign-in,
  pages dir, MCP) prints only when stderr is a terminal; containers keep
  the structured line, which now carries `url=` (Jev: reversible, 0.86).
  The agent prompt is embedded (`phronesis -agent-prompt`) and mirrored in
  `docs/agent-setup.md` (a test keeps them identical); it points the agent
  at the README, admin guide and setup doc, pinned to the release tag.
  Found while verifying: `/.well-known/oauth-protected-resource` returned
  the SPA's HTML and `/mcp` 401s had no `WWW-Authenticate`, so the
  discovery the MCP spec requires was missing (Claude Code still showed
  "Needs authentication" on the old binary, so it may fall back; not
  proven either way). Added RFC 9728 metadata and the header, with
  `scope="read write"`: a client that requests no scope gets a read-only
  grant and every write_page fails (checked: no scope or `read` -> viewer,
  `read write` or `write` -> editor). Consent still caps at the user's
  role. Commit type `feat` (Jev: choice feat, 1.0), so the release is
  v0.2.0, not the v0.1.3 first mentioned. Undo: revert the PR.
