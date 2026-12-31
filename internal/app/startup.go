package app

import (
	"fmt"
	"net"
	"path/filepath"
	"strings"
)

// BrowseURL is the URL a person should open for a server bound to addr.
// PHRONESIS_PUBLIC_URL wins when set. Otherwise an unspecified bind
// address (":8080", "0.0.0.0", "::") becomes localhost, so the printed URL
// is always one a browser can open.
func BrowseURL(publicURL string, addr net.Addr) string {
	if publicURL != "" {
		return strings.TrimRight(publicURL, "/") + "/"
	}
	host, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return "http://" + addr.String() + "/"
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port) + "/"
}

// StartupBanner is the human-facing summary printed to a terminal once the
// port is open: where to click, how to sign in, where pages live and how
// to connect an agent. It never prints a password the operator chose.
func StartupBanner(cfg Config, addr net.Addr, version string) string {
	var b strings.Builder
	url := BrowseURL(cfg.PublicURL, addr)
	fmt.Fprintf(&b, "\n  phronesis %s is running\n\n", version)
	fmt.Fprintf(&b, "  Open      %s\n", url)
	if cfg.AdminPassword == defaultAdminPassword {
		fmt.Fprintf(&b, "  Sign in   %s / %s  (built-in default; set PHRONESIS_ADMIN_PASSWORD)\n", cfg.AdminUser, defaultAdminPassword)
	} else {
		fmt.Fprintf(&b, "  Sign in   %s  (password from PHRONESIS_ADMIN_PASSWORD)\n", cfg.AdminUser)
	}
	pages := cfg.PagesDir
	if abs, err := filepath.Abs(pages); err == nil {
		pages = abs
	}
	fmt.Fprintf(&b, "  Pages     %s\n", pages)
	if cfg.OAuthEnabled && cfg.OAuthIssuer != "" {
		mcpURL := stripTrailingSlash(cfg.OAuthIssuer) + "/mcp"
		fmt.Fprintf(&b, "  MCP       %s\n", mcpURL)
		fmt.Fprintf(&b, "            claude mcp add --transport http phronesis %s\n", mcpURL)
	} else {
		fmt.Fprintf(&b, "  MCP       off; set PHRONESIS_OAUTH_ENABLED=1 and PHRONESIS_OAUTH_ISSUER=%s\n", strings.TrimRight(url, "/"))
	}
	fmt.Fprintf(&b, "  Help      phronesis -help   |   agent setup: phronesis -agent-prompt\n")
	fmt.Fprintf(&b, "  Docs      %s\n", DocsURL(version, "docs/agent-setup.md"))
	fmt.Fprintf(&b, "  Stop      Ctrl+C\n\n")
	return b.String()
}
