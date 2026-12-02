# webplug

> Turn the websites you're logged in to into MCP servers. No API key, no OAuth app: it drives your own browser session.

webplug keeps a real browser ([Camoufox](https://github.com/daijro/camoufox)) logged in for each account and serves every account as an [MCP](https://modelcontextprotocol.io) server. Calls run *inside* the logged-in page, so they look like you. Built for services where the official route is closed, e.g. an enterprise Slack workspace that won't approve an OAuth app.

One connector so far: **Slack** (read-only).

---

## Install (macOS)

```bash
git clone https://github.com/chavisnguyen/webplug.git && cd webplug
make camoufox        # downloads Camoufox (~1.2 GB) and drops its bundled fonts, see below
make run             # serves http://127.0.0.1:3030
```

Open <http://127.0.0.1:3030>, click **+ Add account**, log in in the window that opens. It closes by itself.

Register it with [`mcps`](https://github.com/chavisnguyen/mcps) (or any MCP client):

```bash
mcps add webplug --url http://localhost:3030/mcp
```

Needs Go 1.27+ and the GitHub CLI (`gh`). Node is only needed to change the UI (`make web`).

---

## Features

- **One URL for every account:** `/mcp` merges all accounts, tools are prefixed (`slack-mm__conversations_history`). `/mcp?accounts=a,b` picks some; `/mcp/<account>` gives one with plain tool names.
- **Nothing stays running:** a browser starts on the first call (~1 s), is shared by parallel calls, and closes after 5 idle minutes. About 0.7 GB while in use, 0 when idle.
- **Safe by default:** loopback only, no retries, and a circuit breaker that stops all calls on a 401/403 or a dead session until you log in again.
- **Move machines without re-login:** `webplug export` / `webplug import` carry the sessions in one file.
- **Pluggable:** a connector is one Go package (see `connectors/slack`) and one line in `cmd/webplug/main.go`.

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
| `webplug export [file]` | Write the logged-in sessions to a file (**treat it like a password**) |
| `webplug import <file>` | Load such a file; accounts are created and checked |
| `make camoufox` | Install Camoufox without its fonts (`KEEP_FONTS=1` keeps them) |
| `make test` / `make web` | Run tests / rebuild the UI |

---

## Configuration (env vars)

| Variable | Default | Description |
| :--- | :--- | :--- |
| `WEBPLUG_ADDR` | `127.0.0.1:3030` | Listen address (must be loopback) |
| `WEBPLUG_HOME` | `~/.webplug` | Data: sessions, account list, API token |
| `WEBPLUG_CAMOUFOX` | `$WEBPLUG_HOME/camoufox/...` | Camoufox executable |
| `SLACK_CONCURRENCY` | `4` | Parallel Slack calls per account |
| `SLACK_MIN_GAP_MS` | `50` | Minimum gap between two call starts |

Per-account `idle_minutes` (default 5) and `rate_per_min` (default 1500) go in `~/.webplug/profiles/<name>.json`.

---

## Good to know

- **Camoufox fonts:** it ships ~1,500 font files and loads all of them at every start (~6 s). `make camoufox` drops them (starts in ~1 s, pages render with system fonts). The catch: the browser's font fingerprint becomes your OS's.
- **Your session is the key:** `~/.webplug/profiles/` and any exported file let others act as you. The API token (`~/.webplug/token`) is only for the local UI, which picks it up by itself.
- **Policy:** automating an enterprise account can break its terms of use or get a session revoked. Check before you rely on it.
- Verified on macOS (Apple silicon) with one Slack workspace. No brew formula or background service yet.

---

## License

[MIT](LICENSE)
