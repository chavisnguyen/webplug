// Package slack is the Slack connector: it reads messages through Slack's web API, called from INSIDE the logged-in page.
// Tool names and CSV columns match the older slack-mcp-server so existing scripts only need a new URL.
package slack

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chavisnguyen/webplug/plug"
)

// The xoxc token lives in the session's own localStorage; take the first workspace of the session.
const tokenJS = `(Object.values(JSON.parse(localStorage.localConfig_v2).teams)[0]||{}).token||''`

type conn struct{}

func New() plug.Connector { return conn{} }

func (conn) ID() string       { return "slack" }
func (conn) Name() string     { return "Slack" }
func (conn) StartURL() string { return "https://app.slack.com/client" }

// LightURL: API calls only need app.slack.com's cookies and localStorage, not the Slack web app itself.
func (conn) LightURL() string   { return "https://app.slack.com/robots.txt" }
func (conn) LoggedInJS() string { return tokenJS }
func (conn) TripBody() []string {
	return []string{"invalid_auth", "not_authed", "token_revoked", "account_inactive"}
}

func (conn) Tools(s plug.Session) []plug.Tool {
	gap, _ := strconv.Atoi(os.Getenv("SLACK_MIN_GAP_MS"))
	if gap <= 0 {
		gap = 200
	}
	sl := &Slack{ses: s, gap: time.Duration(gap) * time.Millisecond, users: map[string]user{}}
	return sl.buildTools()
}

// Slack is the state of ONE account. Every call goes through a mutex and is spaced at least gap apart, so even a client
// running many parallel workers looks to Slack like one steady person.
type Slack struct {
	ses plug.Session
	gap time.Duration

	mu    sync.Mutex
	last  time.Time
	token string
	users map[string]user
	// IDs that could not be resolved, so they are not looked up again
	unresolved map[string]bool
}

type user struct{ Name, Real string }

// api calls exactly one Slack method, with no retry. It returns the raw JSON body when ok is true.
func (s *Slack) api(method string, form url.Values) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.gap - time.Since(s.last); d > 0 {
		time.Sleep(d)
	}
	defer func() { s.last = time.Now() }()
	if s.token == "" {
		v, err := s.ses.Eval(tokenJS)
		if err != nil {
			return nil, err
		}
		tok, _ := v.(string)
		if !strings.HasPrefix(tok, "xox") {
			return nil, fmt.Errorf("not logged in to Slack: click Log in in the web UI")
		}
		s.token = tok
	}
	form.Set("token", s.token)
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
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil || r.User.Name == "" {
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
