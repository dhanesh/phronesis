package app

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func tcpAddr(t *testing.T, s string) net.Addr {
	t.Helper()
	a, err := net.ResolveTCPAddr("tcp", s)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestBrowseURL(t *testing.T) {
	cases := []struct{ public, addr, want string }{
		{"", "0.0.0.0:8080", "http://localhost:8080/"},
		{"", "[::]:8090", "http://localhost:8090/"},
		{"", "127.0.0.1:8090", "http://127.0.0.1:8090/"},
		{"", "[::1]:8090", "http://[::1]:8090/"},
		{"https://wiki.example.com/", "0.0.0.0:8080", "https://wiki.example.com/"},
	}
	for _, c := range cases {
		if got := BrowseURL(c.public, tcpAddr(t, c.addr)); got != c.want {
			t.Errorf("BrowseURL(%q, %s) = %q; want %q", c.public, c.addr, got, c.want)
		}
	}
}

func TestStartupBanner(t *testing.T) {
	addr := tcpAddr(t, "127.0.0.1:8090")

	def := StartupBanner(Config{AdminUser: "admin", AdminPassword: defaultAdminPassword, PagesDir: "data/pages"}, addr, "0.1.2")
	for _, want := range []string{"http://127.0.0.1:8090/", "admin / " + defaultAdminPassword, "MCP       off", "PHRONESIS_OAUTH_ISSUER=http://127.0.0.1:8090", "blob/v0.1.2/docs/agent-setup.md"} {
		if !strings.Contains(def, want) {
			t.Errorf("default banner missing %q:\n%s", want, def)
		}
	}
	abs, _ := filepath.Abs("data/pages")
	if !strings.Contains(def, abs) {
		t.Errorf("banner should show the absolute pages dir %q:\n%s", abs, def)
	}

	custom := StartupBanner(Config{
		AdminUser: "admin", AdminPassword: "s3cret-chosen", PagesDir: "/srv/pages",
		OAuthEnabled: true, OAuthIssuer: "http://127.0.0.1:8090/",
	}, addr, "dev")
	if strings.Contains(custom, "s3cret-chosen") {
		t.Fatalf("banner printed an operator-chosen password:\n%s", custom)
	}
	for _, want := range []string{"claude mcp add --transport http phronesis http://127.0.0.1:8090/mcp", "blob/main/docs/agent-setup.md"} {
		if !strings.Contains(custom, want) {
			t.Errorf("oauth banner missing %q:\n%s", want, custom)
		}
	}
}

// Serve must not announce anything when the port is taken, and the error
// must tell the operator how to pick another port.
func TestServeReadyPortInUse(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()

	dir := t.TempDir()
	s, err := NewServer(Config{
		Addr: busy.Addr().String(), PagesDir: filepath.Join(dir, "pages"), FrontendDist: t.TempDir(),
		AdminUser: "admin", AdminPassword: "secret", AuditLog: filepath.Join(dir, "audit.log"),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	called := false
	err = s.ServeReady(context.Background(), time.Second, func(net.Addr) { called = true })
	if err == nil {
		t.Fatal("ServeReady on a busy port returned nil")
	}
	if called {
		t.Error("ready ran although the bind failed")
	}
	if !strings.Contains(err.Error(), "PHRONESIS_ADDR") {
		t.Errorf("error lacks the PHRONESIS_ADDR hint: %v", err)
	}
}

// ready gets the real bound address (":0" resolves to a port) and the
// port accepts connections by the time ready runs.
func TestServeReadyReportsBoundAddress(t *testing.T) {
	dir := t.TempDir()
	s, err := NewServer(Config{
		Addr: "127.0.0.1:0", PagesDir: filepath.Join(dir, "pages"), FrontendDist: t.TempDir(),
		AdminUser: "admin", AdminPassword: "secret", AuditLog: filepath.Join(dir, "audit.log"),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() {
		done <- s.ServeReady(ctx, 2*time.Second, func(a net.Addr) { got <- a })
	}()
	var addr net.Addr
	select {
	case addr = <-got:
	case err := <-done:
		t.Fatalf("ServeReady returned early: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("ready not called within 5s")
	}
	if strings.HasSuffix(addr.String(), ":0") {
		t.Fatalf("ready got the unresolved address %s", addr)
	}
	c, err := net.Dial("tcp", addr.String())
	if err != nil {
		t.Fatalf("dial %s after ready: %v", addr, err)
	}
	c.Close()
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("ServeReady after cancel: %v", err)
	}
}
