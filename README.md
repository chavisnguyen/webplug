# webplug

> Turn logged-in websites into a local [MCP](https://modelcontextprotocol.io) Tool Router (`/mcp`) — no API key or OAuth app required.

webplug runs calls *inside* a lightweight Playwright WebKit session per account, built for services where official APIs/OAuth apps are restricted (e.g. enterprise Slack). Currently supports **Slack** (`read_only` by default; `read_write` toggleable per account).

## Install

**Homebrew:**

```bash
brew install chavisnguyen/webplug/webplug
webplug setup              # downloads Playwright driver + WebKit (~79 MB) once
brew services start webplug
```

**From source** (Go 1.27+, Node only for `make web`):

```bash
git clone https://github.com/chavisnguyen/webplug.git && cd webplug
make setup && make run     # serves http://127.0.0.1:3030
```

Open <http://127.0.0.1:3030>, click **+ Add account**, and log in (the browser closes automatically). Then register with [`mcps`](https://github.com/chavisnguyen/mcps) or any MCP client:

```bash
mcps add webplug --url http://localhost:3030/mcp
```

## Features

- **Unified MCP Router (`/mcp`):** Exposes `list_accounts`, `search_tools`, and `execute_tool` (filter via `?accounts=a,b` or `?connectors=slack`); `/mcp/<account>` serves a single account directly.
- **Zero idle footprint:** Launches WebKit on demand (~0.55 s, ~310 MB active), shares it across parallel calls, and closes after 5 idle minutes.
- **Safe by default:** Loopback-only, `read_only` default, no retries, and a circuit breaker on `401`/`403` or dead sessions until you re-login.
- **Portable & pluggable:** Move sessions via `webplug export` / `webplug import`; add connectors as a Go package in `connectors/` + one line in `cmd/webplug/main.go`.

## Slack tools

| Tool | Arguments | Returns |
| :--- | :--- | :--- |
| `conversations_history` | `channel_id`, `limit`, `cursor`, `oldest` | Messages, newest first (CSV) |
| `conversations_replies` | `channel_id`, `thread_ts`, `limit`, `cursor` | Thread replies (CSV) |
| `channels_me` | `channel_types`, `limit`, `cursor` | DMs and group DMs (CSV) |

CSV output matches `slack-mcp-server` (`Cursor` on the last row). Calls run 4 at a time, 50 ms apart. One account = one workspace (the session's first); add an account per workspace.

## Commands

| Command | Action |
| :--- | :--- |
| `webplug serve` / `make run` | Serve on `127.0.0.1:3030` |
| `webplug setup` / `make setup` | Pre-install Playwright driver + WebKit |
| `webplug export [file]` | Export sessions to a file (**treat as a password**) |
| `webplug import <file>` | Import sessions and verify accounts |
| `webplug version` | Print binary version |
| `make test` / `make web` | Run tests / rebuild UI |

`export`/`import` talk to the running server: pass the same `--addr`/`--home` (or env vars) it was started with.

## Configuration

| Variable | Default | Description |
| :--- | :--- | :--- |
| `WEBPLUG_ADDR` | `127.0.0.1:3030` | Listen address (loopback only) |
| `WEBPLUG_HOME` | `~/.webplug` | Sessions, accounts, and UI token |
| `SLACK_CONCURRENCY` | `4` | Parallel Slack calls per account |
| `SLACK_MIN_GAP_MS` | `50` | Minimum gap between call starts |

Per-account `mode` (`read_only` / `read_write`), `idle_minutes` (default `5`), and `rate_per_min` (default `1500`) live in `~/.webplug/profiles/<name>.json`.

## Notes

- **Security & policy:** `~/.webplug/profiles/` and exported files grant full session access; automating enterprise accounts may violate their Terms of Service.
- **License:** [MIT](LICENSE)
