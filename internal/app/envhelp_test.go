package app

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Every PHRONESIS_* name in non-test Go source under cmd/ and internal/
// must be in EnvVars, and every EnvVars entry must still be read somewhere.
// This keeps `phronesis -help` from falling behind the code.
func TestEnvVarsCoverEveryReadVariable(t *testing.T) {
	re := regexp.MustCompile(`"(PHRONESIS_[A-Z0-9_]+)"`)
	inCode := map[string]bool{}
	for _, root := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			// envhelp.go is the registry itself; scanning it would make
			// every listed name look "read" and hide stale entries.
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || filepath.Base(path) == "envhelp.go" {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, m := range re.FindAllSubmatch(b, -1) {
				inCode[string(m[1])] = true
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
	listed := map[string]bool{}
	for _, v := range EnvVars {
		if listed[v.Name] {
			t.Errorf("%s listed twice in EnvVars", v.Name)
		}
		listed[v.Name] = true
	}
	var missing, stale []string
	for n := range inCode {
		if !listed[n] {
			missing = append(missing, n)
		}
	}
	for n := range listed {
		if !inCode[n] {
			stale = append(stale, n)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	if len(missing) > 0 {
		t.Errorf("read by the code but missing from EnvVars (add them to internal/app/envhelp.go): %v", missing)
	}
	if len(stale) > 0 {
		t.Errorf("listed in EnvVars but no longer read by the code: %v", stale)
	}
}

// The defaults -help prints must be the defaults LoadConfig applies.
func TestEnvVarDefaultsMatchLoadConfig(t *testing.T) {
	for _, v := range EnvVars {
		t.Setenv(v.Name, "") // env() treats empty as unset
	}
	c := LoadConfig()
	b := func(v bool) string {
		if v {
			return "true"
		}
		return ""
	}
	actual := map[string]string{
		"PHRONESIS_ADDR":               c.Addr,
		"PHRONESIS_PUBLIC_URL":         c.PublicURL,
		"PHRONESIS_ENV":                c.Env,
		"PHRONESIS_FRONTEND_DIST":      c.FrontendDist,
		"PHRONESIS_ADMIN_USER":         c.AdminUser,
		"PHRONESIS_ADMIN_PASSWORD":     c.AdminPassword,
		"PHRONESIS_API_KEY":            c.APIKey,
		"PHRONESIS_PAGES_DIR":          c.PagesDir,
		"PHRONESIS_STORE_PATH":         c.StorePath,
		"PHRONESIS_BLOB_DIR":           c.BlobDir,
		"PHRONESIS_AUDIT_LOG":          c.AuditLog,
		"PHRONESIS_SNAPSHOT_DIR":       c.SnapshotDir,
		"PHRONESIS_JOURNAL_PATH":       c.JournalPath,
		"PHRONESIS_OAUTH_ENABLED":      b(c.OAuthEnabled),
		"PHRONESIS_OAUTH_ISSUER":       c.OAuthIssuer,
		"PHRONESIS_OAUTH_KEY_PATH":     c.OAuthKeyPath,
		"PHRONESIS_OIDC_ENABLED":       b(c.OIDCEnabled),
		"PHRONESIS_OIDC_ISSUER":        c.OIDCIssuer,
		"PHRONESIS_OIDC_PROVIDER_URL":  c.OIDCProviderURL,
		"PHRONESIS_OIDC_CLIENT_ID":     c.OIDCClientID,
		"PHRONESIS_OIDC_CLIENT_SECRET": c.OIDCClientSecret,
		"PHRONESIS_OIDC_REDIRECT_URL":  c.OIDCRedirectURL,
		"PHRONESIS_OIDC_AUDIENCE":      c.OIDCAudience,
		"PHRONESIS_OIDC_SECRET":        c.OIDCSecret,
	}
	for _, v := range EnvVars {
		got, ok := actual[v.Name]
		if !ok {
			continue // not a Config field (PHRONESIS_BREAKGLASS is read in internal/auth)
		}
		if got != v.Default {
			t.Errorf("%s: help says default %q, LoadConfig uses %q", v.Name, v.Default, got)
		}
	}
}

func TestWriteUsageListsVariablesAndDocs(t *testing.T) {
	var buf bytes.Buffer
	WriteUsage(&buf, "0.1.2", func() { buf.WriteString("  -version\n") })
	out := buf.String()
	for _, v := range EnvVars {
		if !strings.Contains(out, v.Name) {
			t.Errorf("usage is missing %s", v.Name)
		}
	}
	for _, want := range []string{
		`(default ":8080")`,
		"https://github.com/dhanesh/phronesis/blob/v0.1.2/docs/agent-setup.md",
		"claude mcp add --transport http phronesis http://127.0.0.1:8090/mcp",
		"-agent-prompt",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("usage is missing %q", want)
		}
	}
	if DocsRef("dev") != "main" || DocsRef("0.1.2") != "v0.1.2" {
		t.Errorf("DocsRef: dev=%q 0.1.2=%q", DocsRef("dev"), DocsRef("0.1.2"))
	}
}
