# webplug

**Turn websites you are logged in to into MCP servers.**

webplug keeps a real browser session ([Camoufox](https://github.com/daijro/camoufox), a hardened Firefox) for each
of your accounts and serves every account as an [MCP](https://modelcontextprotocol.io) server. Connectors call the
site's own web API *from inside the logged-in page*, so requests carry the same cookies, TLS fingerprint and
User-Agent as a person using the site.

It exists for services where the official route is closed to you: no API, or OAuth apps that need an admin's
approval (for example an enterprise Slack workspace), and where copying `xoxc`/`xoxd` tokens into a separate server
gets your browser session killed.

```
 website you're logged in to          webplug (one local process)                 your AI tools
┌──────────────────────────┐      ┌────────────────────────────────┐      ┌─────────────────────────┐
│ Slack, WhatsApp, ...     │◄────►│ browser session per account    │◄────►│ Claude Code, scripts, … │
└──────────────────────────┘      │ guard: rate limit + breaker    │      │ /mcp  or  /mcp/<account>│
                                  │ connectors  → MCP tools        │      └─────────────────────────┘
                                  │ web UI to log in & manage      │
                                  └────────────────────────────────┘
```

> **Status: early, personal project.** One connector exists (Slack, read-only). Read [Limitations](#limitations)
> before relying on it, and [Responsible use](#responsible-use) before pointing it at an account you care about.

## Contents

- [Quick start](#quick-start)
- [How it works](#how-it-works)
- [Using it](#using-it)
- [The Slack connector](#the-slack-connector)
- [Safety model](#safety-model)
- [Configuration](#configuration)
- [HTTP API](#http-api)
- [Writing a connector](#writing-a-connector)
- [Project layout](#project-layout)
- [Development](#development)
- [Limitations](#limitations)
- [Responsible use](#responsible-use)

## Quick start

**Requirements**

- Go 1.27+
- A Camoufox build (`make camoufox` installs one on macOS).
- Node and [Vite+](https://viteplus.dev) (`vp`) are needed **only** if you change the web UI. `web/dist` is
  committed, so `go build` works without Node.

**1. Install Camoufox** (macOS; needs the [GitHub CLI](https://cli.github.com), `gh`):

```sh
make camoufox     # downloads ~1.2 GB into ~/.webplug/camoufox and drops its bundled fonts (see below)
```

This runs [`scripts/install-camoufox.sh`](scripts/install-camoufox.sh). **Why it drops the fonts:** Camoufox ships
about 1,500 font files (2 GB) and registers every one of them each time the browser starts. That costs roughly
6 seconds per start; without them it starts in under a second and pages still render with your system fonts
(Latin, Vietnamese, CJK and emoji all checked). The trade-off is that the browser's font list becomes your OS's
rather than Camoufox's spoofed set. That does not matter for logging in to Slack, but it can matter on sites that
fingerprint fonts. Keep them with `KEEP_FONTS=1 make camoufox`.

On other platforms, download a build from the [releases page](https://github.com/daijro/camoufox/releases), empty
its `fonts/` directory for the same speed-up, and point `WEBPLUG_CAMOUFOX` at the executable (see
[Configuration](#configuration)).

**2. Build and run**

```sh
git clone git@github.com:chavisnguyen/webplug.git && cd webplug
make run          # builds ./webplug and serves http://127.0.0.1:3030
```

**3. Log in.** Open <http://127.0.0.1:3030/>, click **+ Add account** under *Slack*, name it (for example `mm`)
and sign in inside the window that opens. The window closes by itself once you are logged in.

**4. Connect your AI tool** to the single aggregated endpoint:

```sh
claude mcp add --transport http webplug http://127.0.0.1:3030/mcp
```

Any MCP client that speaks HTTP works. With [`mcps`](https://github.com/chavisnguyen/mcps):
`mcps add webplug --url http://localhost:3030/mcp`, then `mcps use` in the project folder.

## How it works

1. **One account = one browser profile.** Each account has its own Camoufox profile directory
   (`~/.webplug/profiles/<name>/`), so cookies and local storage never mix.
2. **Browsers run only while needed.** A headless browser starts on the first call (about a second, once Camoufox's
   fonts are dropped, see Quick start) and is reused for the calls that follow. After 5 idle minutes it is closed, so
   an idle account holds no memory. **A browser in use costs about 0.7 GB** (measured). That is low because headless
   calls open a tiny page on the site's origin (the connector's `LightURL`) instead of loading the whole web app, which
   would add ~1.4 GB; only the visible login window loads the real page. It is also why nothing is kept running. At startup each account's login is checked
   briefly, one account at a time, to show *Logged in* / *Not logged in* in the UI. A browser that dies is replaced on
   the next call.
3. **Logging in is a visible window.** *Log in* opens a normal (headed) browser window and watches for the
   connector's "logged in" signal. When it appears the window closes. You do all the typing; webplug does not read
   or store what you enter, it only polls that one signal.
4. **Calls happen inside the page.** A connector gets a `plug.Session` with two methods:
   `Eval` (run JS) and `Fetch` (`fetch()` from the page, with cookies). Everything goes through the account's
   [guard](#safety-model).
5. **MCP is shared.** The MCP protocol is implemented once in `internal/mcp`. A connector only supplies tools.

## Using it

### MCP endpoints

| Endpoint | What you get | Tool names |
|---|---|---|
| `/mcp` | Tools of **every** account in one server | prefixed: `slack-mm__conversations_history` |
| `/mcp?accounts=slack-mm,slack-sun` | Only the listed accounts (unknown name → `404`) | prefixed |
| `/mcp/<account>` | One account | plain: `conversations_history` |

Accounts and connectors added later appear without reconfiguring clients. Tool descriptions on `/mcp` are prefixed
with `[account]` so a model always knows which account it is calling.

The transport is plain HTTP JSON-RPC (`initialize`, `tools/list`, `tools/call`, `ping`), JSON responses only (no SSE),
with an `Mcp-Session-Id` header on `initialize`. Requests must be `POST` with `Content-Type: application/json`.

### Web UI

<http://127.0.0.1:3030/> lists connectors and their accounts:

- **Log in / Log in again**: opens the login window (the primary button turns dark when the account is stopped).
- **⋯ menu**: close the browser, view a screenshot of the current page, clear the breaker, delete the account.
- Status is plain text: *Sleeping · opens on demand*, *Running*, *Waiting for you to log in…*, *Stopped: <reason>*.
- The UI picks up its API token by itself when opened from `127.0.0.1` / `localhost`; you never type it.

## The Slack connector

Read-only. It talks to Slack's web API from the logged-in page, and uses the `xoxc` token that Slack keeps in the
page's local storage (from the workspace the session is logged in to). Tool names and CSV columns deliberately match
the older `slack-mcp-server`, so existing scripts only need a new URL.

| Tool | Arguments | Returns |
|---|---|---|
| `conversations_history` | `channel_id`, `limit` (50), `cursor`, `oldest` | Messages, **newest first** |
| `conversations_replies` | `channel_id`, `thread_ts`, `limit` (50), `cursor` | A thread incl. its first message, oldest first |
| `channels_me` | `channel_types` (`im,mpim`), `limit` (200), `cursor` | Your conversations |

Output is CSV in a single text block.

- Messages: `MsgID, UserID, UserName, RealName, Channel, ThreadTs, Text, Time, Reactions, Cursor`
  - `Time` is RFC 3339 UTC (`2026-08-17T08:01:00Z`); `Reactions` is `name:count|name:count`.
  - `Text` is built the way the older `slack-mcp-server` built it, so existing files do not churn: the message text, or
    its blocks if the text is empty, followed by `. ` and its attachments (`Title: …; Text: …; Blocks: …`). Labelled
    links `<url|label>` become `url - label,` (no comma when the link ends the text); bare links, mentions
    (`<@U123>`, `<#C123>`) and `mailto:` links stay as Slack sends them. Whitespace is collapsed and trimmed. System
    messages (joins, topic changes, …) are not returned. An unresolved user shows as its raw ID; bot messages show
    their `username`. (Email-file metadata is not reproduced.)
  - `Cursor` is set only on the **last row**; pass it back as `cursor` for the next page.
- Conversations: `ID, Name, Purpose, Cursor`. `Name` is `@user` for a DM, `@mpdm-…` for a group DM, `#name` for a channel.

Calls to Slack run **in parallel**: up to 4 at a time (`SLACK_CONCURRENCY`), and no two start closer than 50 ms
apart (`SLACK_MIN_GAP_MS`). A client that fires many requests at once is therefore smoothed into a steady stream
(about 13 calls a second at Slack's ~0.3 s latency) rather than hitting Slack in one burst. Measured on a real sync
of 27 conversations and 114 threads (~200 calls): **38 s in parallel versus 117 s one at a time**, with identical
output. If you see `ratelimited` errors or get logged out, dial it back, e.g. `SLACK_CONCURRENCY=1 SLACK_MIN_GAP_MS=500`.

## Using it on another machine

Export the logged-in sessions to one file, copy it over, import it there. No logging in again.

```sh
webplug export sessions.json      # on the machine where you are logged in (webplug must be running)
webplug import sessions.json      # on the other machine, with webplug running there
```

Then add the MCP on that machine as usual (`mcps add webplug --url http://localhost:3030/mcp`). The file holds the
accounts' cookies and local storage, so **it is your logged-in session: keep it private** (it is written with mode
`0600`). An account that is not logged in is skipped on export. On import an account that does not exist yet is
created. If the site rejects the session (expired, or tied to the old device or network) the import says so for that
account and you log in there the normal way. Tested here by exporting from one instance and importing into an empty
one on the same machine; a different machine or network is up to the site.

## Safety model

webplug assumes that anything that keeps hammering a logged-in session will get that session killed. The guard on
every account exists to stop that, and it sits **below** the connectors so no connector can bypass it.

- **Rate limit:** at most 1,500 calls per minute per account (`429` beyond that). This is a safety net well above the connector's own pacing, to catch a runaway loop.
- **Circuit breaker:** the account **trips** on HTTP `401`/`403`, when a response contains one of the connector's
  `TripBody()` markers (Slack: `invalid_auth`, `not_authed`, `token_revoked`, `account_inactive`), or when the
  session turns out to be logged out. While tripped, every call is refused (`409`) until you log in again or clear
  the warning in the UI.
- **No retries**, at any layer. A failed call is reported, never repeated.
- **Local only.** webplug refuses to bind anything but `127.0.0.1` / `localhost`.
- **`/v1` needs a bearer token** (`~/.webplug/token`, created with mode `0600`). The UI receives it only when the page
  is requested with a loopback `Host`, which blocks DNS-rebinding, and other websites cannot read that response.
- **`/mcp*` needs no token** (MCP clients do not send one) but only accepts a loopback `Host` and
  `Content-Type: application/json`. A web page cannot send that content type cross-origin without a CORS preflight,
  which webplug never allows.

The breaker is held in memory: restarting webplug clears it.

## Configuration

| Variable | Default | Meaning |
|---|---|---|
| `WEBPLUG_ADDR` | `127.0.0.1:3030` | Listen address. Must be loopback. |
| `WEBPLUG_HOME` | `~/.webplug` | Data directory. |
| `WEBPLUG_CAMOUFOX` | `$WEBPLUG_HOME/camoufox/Camoufox.app/Contents/MacOS/camoufox` | Camoufox executable. |
| `WEBPLUG_TOKEN` | contents of `$WEBPLUG_HOME/token` | API token; generated on first run if unset. |
| `SLACK_MIN_GAP_MS` | `50` | Minimum gap between the starts of two Slack calls, per account. |
| `SLACK_CONCURRENCY` | `4` | Maximum Slack calls in flight at once, per account. |

Data directory layout:

```
~/.webplug/
├── token                  API token (0600)
├── camoufox/              browser binary
└── profiles/
    ├── slack-mm.json      account config  {"connector": "slack"}
    └── slack-mm/          browser profile: cookies, local storage (this is your logged-in session)
```

Per-account config accepts `idle_minutes` (default `5`) and `rate_per_min` (default 1500). Keep `profiles/` private:
anyone who can read it can use your sessions.

## HTTP API

These endpoints are what the UI uses. All require `Authorization: Bearer <token>` and a loopback `Host`.

| Method & path | Purpose |
|---|---|
| `GET /v1/connectors` | Connectors with their accounts and live status |
| `POST /v1/connectors/{id}/accounts` | Create an account `{"name": "mm"}` → `slack-mm` |
| `POST /v1/profiles/{name}/login` | Open the login window |
| `POST /v1/profiles/{name}/close` | Close the browser (session stays on disk) |
| `POST /v1/profiles/{name}/reset` | Clear a tripped breaker |
| `GET  /v1/profiles/{name}/screenshot` | PNG of the current page (only while the browser is open) |
| `DELETE /v1/profiles/{name}` | Delete the account **and its saved session** |
| `GET /v1/export` | The logged-in sessions as a file (used by `webplug export`) |
| `POST /v1/import` | Load such a file (used by `webplug import`) |

There is intentionally no endpoint that lets an outside process run `fetch`/`eval` on a session; see
[Limitations](#limitations).

## Writing a connector

A connector is a Go package that implements `plug.Connector`. It never touches the browser, login, rate limiting or
the MCP protocol; webplug does those.

```go
package acme

import "github.com/chavisnguyen/webplug/plug"

type conn struct{}

func New() plug.Connector { return conn{} }

func (conn) ID() string         { return "acme" }                  // account names become acme-<name>
func (conn) Name() string       { return "Acme" }                  // shown in the UI
func (conn) StartURL() string   { return "https://app.acme.test/" }        // opened in the visible login window
func (conn) LightURL() string   { return "https://app.acme.test/robots.txt" } // tiny same-origin page for headless calls
func (conn) LoggedInJS() string { return `!!localStorage.getItem("session")` } // true once logged in
func (conn) TripBody() []string { return []string{"session_expired"} }         // body text meaning "session is dead"

func (conn) Tools(s plug.Session) []plug.Tool {
	return []plug.Tool{{
		Name:        "list_items",
		Description: "List items",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		Handler: func(args map[string]any) (string, error) {
			res, err := s.Fetch(plug.FetchReq{URL: "/api/items", Method: "GET"})
			if err != nil {
				return "", err
			}
			return res.Body, nil
		},
	}}
}
```

Then register it with one line in `connectors()` in `cmd/webplug/main.go`:

```go
return []plug.Connector{slack.New(), acme.New()}
```

Notes:

- `Tools` is called **once per account**, so a connector may keep per-account state (the Slack connector caches the
  token and user names there).
- `Session.Fetch` and `Session.Eval` run inside the page and go through the guard; they return an error when the
  breaker is open, the account is not logged in, or the rate limit is hit.
- Return errors from a `Handler` instead of panicking; they reach the client as an MCP tool error.

## Project layout

```
cmd/webplug/         wiring only; the list of connectors lives here
plug/                public contract: Connector, Session, Tool (connectors depend only on this)
internal/browser/    Launcher and Page interfaces; the Camoufox implementation; browsertest/ is a fake for tests
internal/account/    Account (with Guard), Registry, and the Store interface (FileStore)
internal/mcp/        the shared MCP server
internal/api/        HTTP: web UI, /v1 management API, /mcp endpoints
connectors/slack/    the Slack connector
web/                 React UI (Vite+); built into web/dist and embedded in the binary
```

Dependencies point one way: `cmd → api → account → browser`, and `connectors → plug`. `account` only knows
`browser.Launcher` and `account.Store` as interfaces, so it is tested without a real browser or disk.

## Development

```sh
make test      # go test ./...  (no browser, network or Slack needed)
make build     # ./webplug
make web       # rebuild the UI into web/dist (needs Node + vp); commit the result
make web-dev   # UI with hot reload on :5173; run `make run` in another terminal
make token     # print the API token (only needed to call /v1 by hand)
```

Tests cover the guard (rate limit, breaker on 403 and on body markers, logged-out sessions), account lifecycle and
login, the registry and store, every HTTP route including the loopback and content-type checks, MCP routing and the
aggregated endpoint, and the Slack connector's CSV output. The real Camoufox launcher is not covered by automated
tests.

## Limitations

- **The Camoufox installer supports macOS only**, and webplug's default Camoufox path assumes the macOS app bundle.
- **Dropping Camoufox's bundled fonts changes the browser's font fingerprint** (it becomes your OS's font list). See
  [Quick start](#quick-start).
- **No external connector API.** Connectors are compiled in; adding one means rebuilding. (An HTTP registration API
  was removed when everything was merged into one binary.)
- **Slack is read-only.** The tools return messages in the format of the older server; email-file metadata is not reproduced.
- **The browser fingerprint is not pinned** per account; Camoufox picks its own defaults.
- **The breaker is not persisted**, and there is no per-tool permission model or call log yet.
- **It does not run as a background service.** Start it yourself (`make run`) or wrap it in `launchd`.
- **Single user, single machine.** There is no multi-tenant or cloud mode.
- Verified only on macOS (Apple silicon) against one enterprise Slack workspace.

## Responsible use

webplug drives your own, already-authenticated browser session. That can be against the terms of the service or your
employer's policy (an enterprise Slack workspace in particular), and automated access can get a session revoked or an
account flagged. You are responsible for checking that. It is not affiliated with Slack or any other service it can
connect to, and it ships no credentials: anything that can read `~/.webplug/profiles/` can act as you.
