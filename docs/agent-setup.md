# Agent setup: install phronesis and connect it over MCP

This page holds a prompt you paste into an AI coding agent (Claude Code,
or any agent with a shell and MCP support). The agent installs
phronesis, starts it on a free local port with MCP turned on, connects
itself, and checks that it can read and write pages.

You stay in the loop for two things: you choose the data directory,
and you sign in and click **Approve** when the agent's MCP client
opens the phronesis consent page.

## Get the prompt

- From an installed binary: `phronesis -agent-prompt` prints it, with
  doc links pinned to that release. On macOS:
  `phronesis -agent-prompt | pbcopy`.
- Or copy it from the block below. Its doc links point at `main`.

## The prompt

<!-- Generated from cmd/phronesis/agent_prompt.md ({{DOCS_REF}} = main).
     TestAgentPromptMatchesDocs fails if the two drift. -->

```text
Set up phronesis (a self-hosted Markdown wiki) on this machine and connect it to you over MCP. Work step by step and check each step before the next.

Read these docs first, and follow them where they differ from this prompt:
- Configuration (all PHRONESIS_* variables): https://raw.githubusercontent.com/dhanesh/phronesis/main/README.md (section "Configuration")
- OAuth + MCP setup: https://raw.githubusercontent.com/dhanesh/phronesis/main/docs/admin-guide.md (section "OAuth + MCP setup")
- This setup guide: https://raw.githubusercontent.com/dhanesh/phronesis/main/docs/agent-setup.md
- If phronesis is installed, `phronesis -help` lists every variable with its default.

1. Install. Run `phronesis -version`. It must report version 0.2.0 or newer (older builds lack the MCP sign-in discovery). If the command is missing, install it with Homebrew: `brew install --cask dhanesh/tap/phronesis`; if it is older, run `brew upgrade --cask phronesis`. Without Homebrew, download the archive for this OS and CPU from https://github.com/dhanesh/phronesis/releases/latest and put the `phronesis` binary on PATH.

2. Pick a home. Ask me for a data directory; default to ~/phronesis. Create it. All data (pages, database, keys) goes there, so use absolute paths in step 4: the built-in defaults are relative to the current directory.

3. Pick a free port. Start at 8090 and go up until nothing listens on it (`lsof -nP -iTCP:<port> -sTCP:LISTEN` prints nothing). Do not use 8080 without checking; other tools often hold it.

4. Write the config to <data dir>/phronesis.env with mode 600:
   PHRONESIS_ADDR=127.0.0.1:<port>
   PHRONESIS_OAUTH_ENABLED=1
   PHRONESIS_OAUTH_ISSUER=http://127.0.0.1:<port>
   PHRONESIS_ADMIN_PASSWORD=<generate one: openssl rand -base64 18>
   PHRONESIS_PAGES_DIR=<data dir>/pages
   PHRONESIS_STORE_PATH=<data dir>/phronesis.db
   PHRONESIS_BLOB_DIR=<data dir>/blobs
   PHRONESIS_AUDIT_LOG=<data dir>/audit.log
   PHRONESIS_OAUTH_KEY_PATH=<data dir>/oauth-key.pem
   The issuer must be the exact origin MCP clients use (same host and port as PHRONESIS_ADDR). Never print the password in chat; tell me which file holds it.

5. Start it in the background and keep the log (works from any directory, in bash or zsh):
   (cd <data dir> && set -a && . ./phronesis.env && set +a && exec nohup phronesis > phronesis.log 2>&1) & echo $! > <data dir>/phronesis.pid
   Wait until `phronesis -healthcheck http://127.0.0.1:<port>/api/health` exits 0 (up to 15 seconds). If it fails, read phronesis.log and fix the cause. "address already in use" means go back to step 3.

6. Connect MCP. For Claude Code: `claude mcp add --scope user --transport http phronesis http://127.0.0.1:<port>/mcp` (user scope makes the wiki available in every project; for other MCP clients, add an HTTP server with that URL). Then ask me to authorize it: in Claude Code I run /mcp, pick phronesis and choose Authenticate. My browser opens phronesis; I sign in as admin with the password from phronesis.env and click Approve. If phronesis does not show up in /mcp, ask me to restart Claude Code first. Wait for me to confirm.

7. Verify. Through the phronesis MCP tools: call list_pages, then write_page with name "welcome" and a short Markdown body, then read_page "welcome" and check the body came back. If write_page says "role viewer cannot write pages", the client asked for read-only access: ask me to run /mcp, clear the phronesis authentication and authenticate again, approving write access. Ask me to open http://127.0.0.1:<port>/ and confirm I see the page.

8. Report: the URL, the data directory, the file that holds the password, the log file, how to stop it (`kill $(cat <data dir>/phronesis.pid)`) and how to start it again (the command from step 5). Mention that sign-in sessions and MCP authorizations are kept in memory: after a restart I sign in again and re-run /mcp Authenticate.
```

## What the agent sets up

| Item | Value |
|---|---|
| Web UI | `http://127.0.0.1:<port>/` (printed at start-up) |
| MCP endpoint | `http://127.0.0.1:<port>/mcp` |
| Config file | `<data dir>/phronesis.env` (mode 600, holds the admin password) |
| Data | `<data dir>/pages`, `phronesis.db`, `blobs/`, `oauth-key.pem` |
| Log, pid | `<data dir>/phronesis.log`, `<data dir>/phronesis.pid` |

## How the MCP sign-in works

1. The client calls `/mcp` without a token. phronesis answers `401`
   with `WWW-Authenticate: Bearer resource_metadata=".../.well-known/oauth-protected-resource"`.
2. The client reads that document (RFC 9728), then the authorization
   server metadata at `/.well-known/oauth-authorization-server`, and
   registers itself (RFC 7591; loopback redirect URIs only).
3. Your browser opens the phronesis consent page. You sign in and
   approve. The client gets an access token and calls the wiki tools
   `list_pages`, `read_page`, `write_page` and `search_pages`.

Details: [admin-guide.md, OAuth + MCP setup](admin-guide.md#oauth--mcp-setup).
Every variable and its default: `phronesis -help`, or
[README Configuration](../README.md#configuration).

## Limits

- Sessions and OAuth tokens are kept in memory. After a restart, sign
  in again and re-authorize the MCP client.
- `PHRONESIS_OAUTH_ISSUER` must be the exact origin the client uses.
  `localhost` and `127.0.0.1` are different origins.
