# webplug

> Turn the websites you're logged in to into a local MCP Tool Router. No API key, no OAuth app: it drives your own browser session.

webplug keeps a lightweight Playwright WebKit session logged in for each account and exposes all connected accounts through a unified [MCP](https://modelcontextprotocol.io) Tool Router (`/mcp`). Calls run *inside* the logged-in page, so they look like you. Built for services where the official route is closed, e.g. an enterprise Slack workspace that won't approve an OAuth app.

One connector so far: **Slack** (read-only).

---

## Install (macOS)

```bash
git clone https://github.com/chavisnguyen/webplug.git && cd webplug
make setup           # downloads Playwright driver + WebKit (~79 MB) once
make run             # serves http://127.0.0.1:3030
```

Or manage it as a background service with Homebrew (see `Formula/webplug.rb` for your tap):

```bash
webplug setup
brew services start webplug
```

Open <http://127.0.0.1:3030>, click **+ Add account**, log in in the window that opens. It closes by itself.

Register it with [`mcps`](https://github.com/chavisnguyen/mcps) (or any MCP client):

```bash
mcps add webplug --url http://localhost:3030/mcp
```

Needs Go 1.27+. Node is only needed to change the UI (`make web`).

---

## Features

- **Unified MCP Tool Router (`/mcp`):** Exposes `list_accounts`, `search_tools`, and `execute_tool` across all connected accounts so LLMs don't have to load every tool schema upfront. Filter with `?accounts=a,b` or `?connectors=slack`. `/mcp/<account>` still exposes that single account's tools directly.
- **Nothing stays running:** A browser starts on the first call (~0.55 s), is shared by parallel calls, and closes after 5 idle minutes. ~310 MB while in use, 0 when idle.
- **Safe by default:** Loopback only, new accounts default to `read_only` (toggle write access per account in the web UI), no retries, and a circuit breaker that stops all calls on a 401/403 or dead session until you log in again.
- **Move machines without re-login:** `webplug export` / `webplug import` carry the sessions in one file.
- **Pluggable:** A connector is one Go package (see `connectors/slack`) and one line in `cmd/webplug/main.go`.

---

## Slack tools

| Tool | Arguments | Returns |
| :--- | :--- | :--- |
| `conversations_history` | `channel_id`, `limit`, `cursor`, `oldest` | Messages, newest first (CSV) |
| `conversations_replies` | `channel_id`, `thread_ts`, `limit`, `cursor` | A thread (CSV) |
| `channels_me` | `channel_types`, `limit`, `cursor` | Your DMs and group DMs (CSV) |

Output matches the older `slack-mcp-server` (columns, text rules, `Cursor` on the last row), so existing scripts only need a new URL. Calls run 4 at a time, 50 ms apart.

---

## Commands

| Command | Action |
| :--- | :--- |
| `make run` | Build and serve on `127.0.0.1:3030` |
| `webplug setup` | Pre-install Playwright driver + WebKit browser |
| `webplug version` | Print the binary version |
| `webplug export [file]` | Write the logged-in sessions to a file (**treat it like a password**) |
| `webplug import <file>` | Load such a file; accounts are created and checked |
| `make test` / `make web` | Run tests / rebuild the UI |

---

## Configuration (env vars)

| Variable | Default | Description |
| :--- | :--- | :--- |
| `WEBPLUG_ADDR` | `127.0.0.1:3030` | Listen address (must be loopback) |
| `WEBPLUG_HOME` | `~/.webplug` | Data: sessions, account list, API token |
| `SLACK_CONCURRENCY` | `4` | Parallel Slack calls per account |
| `SLACK_MIN_GAP_MS` | `50` | Minimum gap between two call starts |

Per-account `mode` (`read_only` or `read_write`), `idle_minutes` (default 5), and `rate_per_min` (default 1500) go in `~/.webplug/profiles/<name>.json`.

---

## Good to know

- **Your session is the key:** `~/.webplug/profiles/` and any exported file let others act as you. The API token (`~/.webplug/token`) is only for the local UI, which picks it up by itself.
- **Policy:** Automating an enterprise account can break its terms of use or get a session revoked. Check before you rely on it.
- Verified on macOS (Apple silicon). No brew formula or background service yet.

---

## License

[MIT](LICENSE)
