// Package slack là connector Slack: đọc tin nhắn qua Web API của Slack, gọi từ TRONG trang web đã đăng nhập.
// Tên tool và cột CSV giữ y hệt slack-mcp-server cũ để sync-slack-mm.go chỉ cần đổi URL.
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

// xoxc nằm trong localStorage của chính phiên; lấy workspace đầu tiên của phiên.
const tokenJS = `(Object.values(JSON.parse(localStorage.localConfig_v2).teams)[0]||{}).token||''`

type conn struct{}

func New() plug.Connector { return conn{} }

func (conn) ID() string         { return "slack" }
func (conn) Name() string       { return "Slack" }
func (conn) StartURL() string   { return "https://app.slack.com/client" }
func (conn) LoggedInJS() string { return tokenJS }
func (conn) TripBody() []string {
	return []string{"invalid_auth", "not_authed", "token_revoked", "account_inactive"}
}

func (conn) Tools(s plug.Session) []plug.Tool {
	gap, _ := strconv.Atoi(os.Getenv("SLACK_MIN_GAP_MS"))
	if gap <= 0 {
		gap = 700
	}
	sl := &Slack{ses: s, gap: time.Duration(gap) * time.Millisecond, users: map[string]user{}}
	return sl.buildTools()
}

// Slack là trạng thái của MỘT tài khoản. Mọi call đi qua một mutex và cách nhau tối thiểu gap: dù client
// chạy nhiều worker song song, Slack chỉ thấy nhịp đều của một người dùng.
type Slack struct {
	ses plug.Session
	gap time.Duration

	mu    sync.Mutex
	last  time.Time
	token string
	users map[string]user
}

type user struct{ Name, Real string }

// api gọi đúng một method Slack, không retry. Trả nguyên body JSON khi ok:true.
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
			return nil, fmt.Errorf("chưa đăng nhập Slack: bấm Đăng nhập trên trang quản lý")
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

// userOf tra và nhớ tên người dùng; lỗi thì trả rỗng (không làm hỏng cả trang tin nhắn).
func (s *Slack) userOf(id string) user {
	s.mu.Lock()
	u, ok := s.users[id]
	s.mu.Unlock()
	if ok || id == "" {
		return u
	}
	if b, err := s.api("users.info", url.Values{"user": {id}}); err == nil {
		var r struct {
			User struct {
				Name    string `json:"name"`
				Profile struct {
					RealName string `json:"real_name"`
				} `json:"profile"`
			} `json:"user"`
		}
		json.Unmarshal(b, &r)
		u = user{Name: r.User.Name, Real: r.User.Profile.RealName}
	}
	s.mu.Lock()
	s.users[id] = u
	s.mu.Unlock()
	return u
}
