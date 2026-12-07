// Package slack is the Slack connector: it reads messages through Slack's web API, called from INSIDE the logged-in page.
// Tool names and CSV columns match the older slack-mcp-server so existing scripts only need a new URL.
package slack

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chavisnguyen/webplug/plug"
)

// The xoxc token lives in the session's own localStorage; take the first workspace of the session.
const tokenJS = `(()=>{try{return (Object.values(JSON.parse(localStorage.localConfig_v2).teams)[0]||{}).token||''}catch{return ''}})()`

type conn struct{}

func New() plug.Connector { return conn{} }

func (conn) ID() string       { return "slack" }
func (conn) Name() string     { return "Slack" }
func (conn) StartURL() string { return "https://app.slack.com/client" }

// LightURL: API calls only need app.slack.com's cookies and localStorage, not the Slack web app itself.
func (conn) LightURL() string   { return "https://app.slack.com/robots.txt" }
func (conn) LoggedInJS() string { return tokenJS }

// Slack errors that mean the session is dead.
var authErrors = []string{"invalid_auth", "not_authed", "token_revoked", "account_inactive"}

// TripBody matches the JSON error field, not the bare word: message text that mentions "invalid_auth" is
// JSON-escaped (\"error\":\"...\") and so can never match `"error":"invalid_auth"`.
func (conn) TripBody() []string {
	out := make([]string, len(authErrors))
	for i, e := range authErrors {
		out[i] = `"error":"` + e + `"`
	}
	return out
}

func (conn) Tools(s plug.Session) []plug.Tool {
	sl := &Slack{
		ses:   s,
		gap:   time.Duration(envInt("SLACK_MIN_GAP_MS", 50)) * time.Millisecond,
		sem:   make(chan struct{}, envInt("SLACK_CONCURRENCY", 4)),
		users: map[string]user{},
	}
	return sl.buildTools()
}

func envInt(name string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil && n > 0 {
		return n
	}
	return def
}

// Slack is the state of ONE account. Calls run in parallel, but at most SLACK_CONCURRENCY at a time and no two
// start closer together than SLACK_MIN_GAP_MS, so a burst from a many-worker client is smoothed into a steady,
// modest stream instead of hitting Slack all at once.
type Slack struct {
	ses plug.Session
	gap time.Duration
	sem chan struct{} // one slot per call in flight

	pmu  sync.Mutex // spaces call starts
	last time.Time

	tmu   sync.Mutex // the token is read once
	token string

	mu    sync.Mutex // users cache
	users map[string]user
	// IDs that could not be resolved, so they are not looked up again
	unresolved map[string]bool
}

type user struct{ Name, Real string }

// pace blocks until at least gap has passed since the previous call started.
func (s *Slack) pace() {
	s.pmu.Lock()
	defer s.pmu.Unlock()
	if d := s.gap - time.Since(s.last); d > 0 {
		time.Sleep(d)
	}
	s.last = time.Now()
}

// tokenValue reads the xoxc token from the logged-in page once and remembers it.
func (s *Slack) tokenValue() (string, error) {
	s.tmu.Lock()
	defer s.tmu.Unlock()
	if s.token != "" {
		return s.token, nil
	}
	v, err := s.ses.Eval(tokenJS)
	if err != nil {
		return "", err
	}
	tok, _ := v.(string)
	if !strings.HasPrefix(tok, "xox") {
		return "", fmt.Errorf("not logged in to Slack: click Log in in the web UI")
	}
	s.token = tok
	return tok, nil
}

func (s *Slack) invalidateToken() {
	s.tmu.Lock()
	s.token = ""
	s.tmu.Unlock()
}

// api calls exactly one Slack method, with no retry. It returns the raw JSON body when ok is true.
func (s *Slack) api(method string, form url.Values) ([]byte, error) {
	s.sem <- struct{}{}
	defer func() { <-s.sem }()
	s.pace()
	tok, err := s.tokenValue()
	if err != nil {
		return nil, err
	}
	form.Set("token", tok)
	res, err := s.ses.Fetch(plug.FetchReq{
		URL: "/api/" + method, Method: "POST",
		Headers: map[string]string{"content-type": "application/x-www-form-urlencoded"},
		Body:    form.Encode(),
	})
	if err != nil {
		return nil, err
	}
	var ok struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	json.Unmarshal([]byte(res.Body), &ok)
	if res.Status != 200 || !ok.OK {
		if res.Status != 200 || slices.Contains(authErrors, ok.Error) {
			s.invalidateToken() // re-read the token on the next call, in case the user logs in again
		}
		if ok.Error == "" {
			ok.Error = fmt.Sprintf("HTTP %d", res.Status)
		}
		return nil, fmt.Errorf("slack %s: %s", method, ok.Error)
	}
	return []byte(res.Body), nil
}

// lookup resolves a user ID to a name, remembering the answer (also a failed one, so it is tried once).
func (s *Slack) lookup(id string) (user, bool) {
	if id == "" {
		return user{}, false
	}
	s.mu.Lock()
	u, found := s.users[id]
	failed := s.unresolved[id]
	s.mu.Unlock()
	if found {
		return u, true
	}
	if failed {
		return user{}, false
	}
	b, err := s.api("users.info", url.Values{"user": {id}})
	var r struct {
		User struct {
			Name     string `json:"name"`
			RealName string `json:"real_name"`
			Profile  struct {
				RealName string `json:"real_name"`
			} `json:"profile"`
		} `json:"user"`
	}
	if err == nil {
		json.Unmarshal(b, &r)
	}
	if err != nil {
		return user{}, false // transient error: don't poison the unresolved cache
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.User.Name == "" {
		if s.unresolved == nil {
			s.unresolved = map[string]bool{}
		}
		s.unresolved[id] = true
		return user{}, false
	}
	real := r.User.RealName
	if real == "" {
		real = r.User.Profile.RealName
	}
	u = user{Name: r.User.Name, Real: real}
	s.users[id] = u
	return u, true
}

// userOf is lookup for callers that only want names (empty when unknown).
func (s *Slack) userOf(id string) user {
	u, _ := s.lookup(id)
	return u
}
