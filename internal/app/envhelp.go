package app

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"text/tabwriter"
)

// EnvVar documents one PHRONESIS_* environment variable for `phronesis -help`.
// TestEnvVarsCoverEveryReadVariable fails when the code reads a variable
// that is not listed here, and TestEnvVarDefaultsMatchLoadConfig fails when
// a listed default drifts from LoadConfig.
type EnvVar struct {
	Name    string
	Group   string
	Default string // "" means unset/disabled by default
	Secret  bool   // holds a credential; never echo its value
	Desc    string
}

// EnvVars is the help-text registry, in display order.
var EnvVars = []EnvVar{
	{Name: "PHRONESIS_ADDR", Group: "Server", Default: ":8080", Desc: "listen address, e.g. 127.0.0.1:8090 (localhost only) or :8090 (all interfaces)"},
	{Name: "PHRONESIS_PUBLIC_URL", Group: "Server", Desc: "browser-facing base URL; used for SSO redirects and the URL printed at start-up"},
	{Name: "PHRONESIS_ENV", Group: "Server", Desc: "set to \"production\" to refuse unsafe defaults (e.g. the default admin password)"},
	{Name: "PHRONESIS_FRONTEND_DIST", Group: "Server", Default: "./frontend/dist", Desc: "built frontend directory; release builds embed the UI and ignore this"},

	{Name: "PHRONESIS_ADMIN_USER", Group: "Sign-in", Default: "admin", Desc: "built-in admin username"},
	{Name: "PHRONESIS_ADMIN_PASSWORD", Group: "Sign-in", Default: defaultAdminPassword, Secret: true, Desc: "built-in admin password; change it before anyone else can reach the server"},
	{Name: "PHRONESIS_API_KEY", Group: "Sign-in", Secret: true, Desc: "legacy single shared bearer key; prefer per-user API keys (docs/admin-guide.md)"},
	{Name: "PHRONESIS_BREAKGLASS", Group: "Sign-in", Secret: true, Desc: "Argon2id PHC hash of a break-glass admin secret; /admin/break-glass 404s when unset"},

	{Name: "PHRONESIS_PAGES_DIR", Group: "Storage", Default: "./data/pages", Desc: "Markdown pages (the source of truth)"},
	{Name: "PHRONESIS_STORE_PATH", Group: "Storage", Default: "./data/phronesis.db", Desc: "SQLite store for users, API keys and audit events"},
	{Name: "PHRONESIS_BLOB_DIR", Group: "Storage", Default: "./data/blobs", Desc: "uploaded attachments"},
	{Name: "PHRONESIS_AUDIT_LOG", Group: "Storage", Default: "./data/audit.log", Desc: "audit file sink, used when the SQLite store is disabled"},
	{Name: "PHRONESIS_SNAPSHOT_DIR", Group: "Storage", Desc: "hourly workspace snapshots; unset disables"},
	{Name: "PHRONESIS_JOURNAL_PATH", Group: "Storage", Desc: "push-spillover journal; unset disables the /api/readyz journal check"},

	{Name: "PHRONESIS_OAUTH_ENABLED", Group: "MCP (OAuth 2.1)", Desc: "set to 1 to serve the MCP endpoint at /mcp and the OAuth server agents sign in with"},
	{Name: "PHRONESIS_OAUTH_ISSUER", Group: "MCP (OAuth 2.1)", Desc: "required with OAuth: the exact origin clients use, e.g. http://127.0.0.1:8090"},
	{Name: "PHRONESIS_OAUTH_KEY_PATH", Group: "MCP (OAuth 2.1)", Default: "./data/oauth-key.pem", Desc: "token signing key; generated on first start"},

	{Name: "PHRONESIS_OIDC_ENABLED", Group: "Single sign-on (OIDC)", Desc: "set to 1 to accept an OIDC identity provider"},
	{Name: "PHRONESIS_OIDC_ISSUER", Group: "Single sign-on (OIDC)", Desc: "IdP issuer URL"},
	{Name: "PHRONESIS_OIDC_PROVIDER_URL", Group: "Single sign-on (OIDC)", Desc: "IdP discovery base URL, when it differs from the issuer"},
	{Name: "PHRONESIS_OIDC_CLIENT_ID", Group: "Single sign-on (OIDC)", Desc: "client ID registered at the IdP; enables browser SSO"},
	{Name: "PHRONESIS_OIDC_CLIENT_SECRET", Group: "Single sign-on (OIDC)", Secret: true, Desc: "client secret registered at the IdP"},
	{Name: "PHRONESIS_OIDC_REDIRECT_URL", Group: "Single sign-on (OIDC)", Desc: "callback URL; defaults from PHRONESIS_PUBLIC_URL"},
	{Name: "PHRONESIS_OIDC_AUDIENCE", Group: "Single sign-on (OIDC)", Desc: "expected token audience"},
	{Name: "PHRONESIS_OIDC_SECRET", Group: "Single sign-on (OIDC)", Secret: true, Desc: "HMAC secret for the development stub (no client ID)"},
}

var semverRe = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)

// DocsRef returns the git ref docs links should point at: the release tag
// for a release build, main otherwise.
func DocsRef(version string) string {
	if semverRe.MatchString(version) {
		return "v" + strings.TrimPrefix(version, "v")
	}
	return "main"
}

// DocsURL links to a repo path (e.g. "docs/agent-setup.md") at the ref
// matching this build.
func DocsURL(version, path string) string {
	return "https://github.com/dhanesh/phronesis/blob/" + DocsRef(version) + "/" + path
}

// WriteUsage prints `phronesis -help`. flags prints the flag list
// (flag.PrintDefaults with its output set to w).
func WriteUsage(w io.Writer, version string, flags func()) {
	fmt.Fprintf(w, `phronesis %s: a Markdown wiki server. Pages are plain .md files on disk.

Usage:
  phronesis                    start the server; configure it with the environment variables below
  phronesis -version           print version information
  phronesis -agent-prompt      print a prompt that has an AI agent install, start and connect phronesis
  phronesis -healthcheck URL   exit 0 if URL answers 200 (for container health checks)

Quick start:
  PHRONESIS_ADDR=127.0.0.1:8090 PHRONESIS_PAGES_DIR=~/wiki phronesis
  Then open the URL it prints and sign in as admin.

Connect an AI agent over MCP (issuer and address must name the same origin):
  PHRONESIS_ADDR=127.0.0.1:8090 PHRONESIS_OAUTH_ENABLED=1 \
    PHRONESIS_OAUTH_ISSUER=http://127.0.0.1:8090 phronesis
  claude mcp add --transport http phronesis http://127.0.0.1:8090/mcp
  In Claude Code run /mcp, pick phronesis, sign in and approve in the browser.

Flags:
`, version)
	flags()
	fmt.Fprintln(w, "\nEnvironment variables (relative paths resolve against the current directory):")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	group := ""
	for _, v := range EnvVars {
		if v.Group != group {
			group = v.Group
			fmt.Fprintf(tw, "\n %s\n", group)
		}
		desc := v.Desc
		if v.Default != "" {
			desc += fmt.Sprintf(" (default %q)", v.Default)
		}
		if v.Secret {
			desc += " [secret]"
		}
		fmt.Fprintf(tw, "  %s\t%s\n", v.Name, desc)
	}
	_ = tw.Flush()
	fmt.Fprintf(w, `
Docs:
  Agent setup   %s
  Configuration %s
  Admin + MCP   %s
`, DocsURL(version, "docs/agent-setup.md"), DocsURL(version, "README.md#configuration"), DocsURL(version, "docs/admin-guide.md"))
}
