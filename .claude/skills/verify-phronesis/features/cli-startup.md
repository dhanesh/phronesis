# cli-startup: Run the binary, read -help, open the printed URL

- id: cli-startup
- proven: 84caf2ce030ef9a3c9bd94d18f91b5beeb8bd5cd
- anchors: cmd/phronesis/main.go, cmd/phronesis/agent_prompt.md, internal/app/envhelp.go, internal/app/startup.go, internal/app/server.go:ServeReady, docs/agent-setup.md

## What it is

What a person sees when they run `phronesis` themselves. `-help` lists every `PHRONESIS_*` variable with its default, plus quick-start and MCP commands and docs links, on stdout with exit 0. `-agent-prompt` prints the prompt that has an AI agent install, start and connect phronesis (same text as `docs/agent-setup.md`). The server binds its port before it logs `listening`. A port already in use exits 1 with a `PHRONESIS_ADDR` hint and no `listening` line. A good start logs `msg=listening ... url=<url>`, and that URL serves the UI. On a terminal it also prints a banner (URL, sign-in, pages dir, MCP, docs).

## How to reach it

- `./phronesis -help`, `./phronesis -agent-prompt` (binary from `make build` at the repo root).
- `PHRONESIS_ADDR=<host:port> ./phronesis`: the stderr log, and the banner when stderr is a terminal.

## Drive it

```sh
node "$SKILL/scripts/drive.mjs" cli-startup "$INSTANCE"
```

Expected: exit code 0 and JSON with `"ok": true`. Checks: help_exit_0_on_stdout, help_lists_variables_with_defaults, help_links_docs, agent_prompt_printed, busy_port_exits_nonzero_with_hint, busy_port_never_says_listening, start_logs_resolved_url, start_url_serves_ui, no_banner_when_not_a_terminal.
Exit 1 means a check failed (each failed check has `"ok": false` and a `detail`); exit 2 means the instance is not running.

## Proof

`help.txt` lists the variables with defaults; `agent-prompt.txt` holds the prompt; `busy-port.log` shows `address already in use: ... PHRONESIS_ADDR` and no `listening`; `start.log` shows `msg=listening ... url=http://127.0.0.1:<port>/`, and the drive fetched that URL and got the UI's HTML.
Artifacts are listed in the JSON `artifacts` array (under `.verify-run/<instance>/artifacts/cli-startup/`); pass each to `record --artifact`.
Side effect to record: the start run writes only under its scratch data dir (artifacts/cli-startup/data-*), never ./data.

## Gotchas

- The instance is only a held port for the busy-port check; any launched instance works.
- The banner needs a terminal on stderr, which the drive does not have, so the drive checks that it is absent. To see the banner, run the binary in a terminal pane; its content is unit-tested in internal/app/startup_test.go.
- The built binary must be from HEAD (`make build`), or -help shows an older registry.
