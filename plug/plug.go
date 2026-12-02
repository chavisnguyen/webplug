// Package plug is the only interface a connector needs to know.
// A connector never touches the browser, login or rate limiting: webplug does all of that. A connector only declares
// "which page, and am I logged in" and provides MCP tools that call the web through a Session.
package plug

type FetchReq struct {
	URL     string            `json:"url"`
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

type FetchRes struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

// Session is a logged-in account; every call runs INSIDE the real browser's page.
// No retries. When the breaker is open or the rate limit is hit, calls return an error.
type Session interface {
	Eval(expr string) (any, error)    // JS expression (may be async), returns its value
	Fetch(FetchReq) (FetchRes, error) // fetch() from inside the page, carrying the session's cookies
}

type Tool struct {
	Name        string                                    `json:"name"`
	Description string                                    `json:"description"`
	InputSchema map[string]any                            `json:"inputSchema"`
	ReadOnly    bool                                      `json:"-"`
	Handler     func(args map[string]any) (string, error) `json:"-"`
}

type Connector interface {
	ID() string             // "slack"; also the prefix of account names: slack-mm
	Name() string           // "Slack", shown in the web UI
	StartURL() string       // page opened for logging in (the visible window)
	LightURL() string       // tiny page on the same origin, opened for headless calls instead of StartURL: calls only need the origin's cookies and storage, and loading the whole web app costs ~1.4 GB
	LoggedInJS() string     // JS expression, true once logged in
	TripBody() []string     // response text meaning the session is dead (e.g. "invalid_auth") → breaker trips
	Tools(s Session) []Tool // called once per account
}
