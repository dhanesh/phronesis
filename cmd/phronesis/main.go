package main

import (
	"context"
	_ "embed"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/dhanesh/phronesis/internal/app"
	"github.com/dhanesh/phronesis/internal/redact"
)

// Build-time metadata. Each var is overridden via `-ldflags "-X main.<name>=..."`
// during `make release` (see .goreleaser.yaml). Defaults fire for `go run` and
// unflagged `go build`, which is how developers work day-to-day.
//
// `buildTime` is the git commit time (SOURCE_DATE_EPOCH), NOT wall-clock
// build time — this is what makes two builds of the same tag on different
// machines produce byte-identical binaries. See RT-2 and TN1.
//
// Satisfies: RT-2, O3.
var (
	version   = "dev"
	commit    = "none"
	buildTime = "unknown"
)

// drainTimeout bounds the graceful shutdown window on SIGTERM / SIGINT.
// Tuned to fit inside typical k8s terminationGracePeriodSeconds (default 30s).
//
// Satisfies: O5, RT-12.1, INT-10
const drainTimeout = 30 * time.Second

// agentPrompt is printed by -agent-prompt. docs/agent-setup.md carries the
// same text (TestAgentPromptMatchesDocs keeps them in step).
//
//go:embed agent_prompt.md
var agentPrompt string

// renderAgentPrompt fills in the docs ref for this build (release tag, or
// main for dev builds).
func renderAgentPrompt(version string) string {
	return strings.ReplaceAll(agentPrompt, "{{DOCS_REF}}", app.DocsRef(version))
}

// stderrIsTerminal reports whether a person is likely watching stderr, so
// the start-up banner goes to terminals and not to container log pipelines
// (which still get the structured "listening" line).
func stderrIsTerminal() bool {
	fi, err := os.Stderr.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func main() {
	showVersion := flag.Bool("version", false, "print version information and exit")
	healthcheck := flag.String("healthcheck", "", "GET <url> (e.g. http://127.0.0.1:8080/api/readyz) and exit 0 on 200; for container health checks in images without curl")
	showAgentPrompt := flag.Bool("agent-prompt", false, "print a prompt that has an AI agent install, start and connect phronesis over MCP, then exit")
	flag.Usage = func() {
		app.WriteUsage(flag.CommandLine.Output(), version, flag.PrintDefaults)
	}
	// An explicit -h/-help is a request, not an error: print to stdout so
	// `phronesis -help | less` works, and exit 0.
	for _, a := range os.Args[1:] {
		if a == "-h" || a == "-help" || a == "--help" || a == "--h" {
			flag.CommandLine.SetOutput(os.Stdout)
			flag.Usage()
			return
		}
	}
	flag.Parse()

	if *showAgentPrompt {
		fmt.Print(renderAgentPrompt(version))
		return
	}

	if *healthcheck != "" {
		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Get(*healthcheck)
		if err != nil {
			fmt.Fprintln(os.Stderr, "healthcheck:", err)
			os.Exit(1)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			fmt.Fprintln(os.Stderr, "healthcheck: HTTP", resp.StatusCode)
			os.Exit(1)
		}
		return
	}

	if *showVersion {
		// Single-line format keeps scripting simple: `phronesis --version | awk ...`
		// Four fields — version (tag), commit (sha), buildTime (commit time),
		// goVersion (runtime-resolved) — map 1:1 to O3's contract.
		fmt.Printf("phronesis version=%s commit=%s buildTime=%s go=%s\n",
			version, commit, buildTime, runtime.Version())
		return
	}

	// Satisfies: RT-6 (BINDING) — bearer-token redaction at every egress.
	// Wrap the default slog handler so every logger downstream of
	// slog.Default() (i.e. the entire codebase) inherits redaction. Keeps
	// secrets out of logs even if a handler forgets to redact explicitly.
	slog.SetDefault(slog.New(redact.NewSlogHandler(slog.NewTextHandler(os.Stderr, nil))))

	cfg := app.LoadConfig()
	server, err := app.NewServer(cfg)
	if err != nil {
		slog.Error("create server", slog.String("err", err.Error()))
		os.Exit(1)
	}

	// INT-10: SIGTERM/SIGINT cancels ctx, which triggers the server's graceful
	// shutdown: HTTP stops accepting new connections, in-flight requests drain,
	// then background goroutines (audit, snapshot, CRDT) close.
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	ready := func(addr net.Addr) {
		slog.Info("listening",
			slog.String("version", version),
			slog.String("addr", addr.String()),
			slog.String("url", app.BrowseURL(cfg.PublicURL, addr)),
		)
		if stderrIsTerminal() {
			fmt.Fprint(os.Stderr, app.StartupBanner(cfg, addr, version))
		}
	}
	if err := server.ServeReady(ctx, drainTimeout, ready); err != nil {
		slog.Error("serve", slog.String("err", err.Error()))
		os.Exit(1)
	}
	slog.Info("stopped cleanly")
}
