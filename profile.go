package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chavisnguyen/webplug/plug"
	pw "github.com/mxschmitt/playwright-go"
)

// Một profile = một tài khoản của một connector (vd slack-mm). Cookie, localStorage nằm riêng trong
// ~/.webplug/profiles/<tên>/, cấu hình trong ~/.webplug/profiles/<tên>.json.
type Config struct {
	Connector   string `json:"connector"`
	IdleMinutes int    `json:"idle_minutes,omitempty"` // tự đóng trình duyệt sau chừng này phút rảnh (mặc định 15)
	RatePerMin  int    `json:"rate_per_min,omitempty"` // tối đa lời gọi/phút (mặc định 120)
}

func (c *Config) defaults() {
	if c.IdleMinutes <= 0 {
		c.IdleMinutes = 15
	}
	if c.RatePerMin <= 0 {
		c.RatePerMin = 120
	}
}

type Profile struct {
	Name string
	Cfg  Config
	conn plug.Connector
	m    *Manager

	mu   sync.Mutex // giữ trình duyệt: mọi thao tác trên page đi qua đây
	ctx  pw.BrowserContext
	page pw.Page
	idle *time.Timer

	smu       sync.Mutex // trạng thái đọc nhanh, không bao giờ giữ lâu
	open      bool
	loggingIn bool
	tripped   string
	last      time.Time
	hits      []time.Time
	tools     []plug.Tool
}

type Manager struct {
	dir        string // ~/.webplug
	camoufox   string
	pw         *pw.Playwright
	connectors map[string]plug.Connector
	mu         sync.Mutex
	profiles   map[string]*Profile
}

func (m *Manager) profileDir(name string) string { return filepath.Join(m.dir, "profiles", name) }
func (m *Manager) cfgPath(name string) string    { return filepath.Join(m.dir, "profiles", name+".json") }

func (m *Manager) load() {
	files, _ := filepath.Glob(filepath.Join(m.dir, "profiles", "*.json"))
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		var c Config
		b, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(b, &c) != nil {
			continue
		}
		conn := m.connectors[c.Connector]
		if conn == nil {
			fmt.Fprintf(os.Stderr, "bỏ qua %s: không có connector %q\n", name, c.Connector)
			continue
		}
		c.defaults()
		m.profiles[name] = &Profile{Name: name, Cfg: c, conn: conn, m: m}
	}
}

func (m *Manager) get(name string) *Profile {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.profiles[name]
}

// create thêm một tài khoản cho connector; short "mm" → "slack-mm".
func (m *Manager) create(connID, short string) (*Profile, error) {
	conn := m.connectors[connID]
	if conn == nil {
		return nil, fmt.Errorf("không có connector %q", connID)
	}
	name := strings.ToLower(strings.TrimSpace(short))
	if !strings.HasPrefix(name, connID+"-") {
		name = connID + "-" + name
	}
	if !validName(name) || name == connID+"-" {
		return nil, fmt.Errorf("tên chỉ gồm a-z 0-9 - _")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.profiles[name] != nil {
		return nil, fmt.Errorf("đã có tài khoản %s", name)
	}
	c := Config{Connector: connID}
	if err := os.MkdirAll(filepath.Join(m.dir, "profiles"), 0o700); err != nil {
		return nil, err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := os.WriteFile(m.cfgPath(name), b, 0o600); err != nil {
		return nil, err
	}
	c.defaults()
	p := &Profile{Name: name, Cfg: c, conn: conn, m: m}
	m.profiles[name] = p
	return p, nil
}

func (m *Manager) remove(name string) error {
	p := m.get(name)
	if p == nil {
		return fmt.Errorf("không có tài khoản %q", name)
	}
	p.mu.Lock()
	p.closeLocked()
	p.mu.Unlock()
	m.mu.Lock()
	delete(m.profiles, name)
	m.mu.Unlock()
	os.Remove(m.cfgPath(name))
	return os.RemoveAll(m.profileDir(name))
}

func (m *Manager) closeAll() {
	m.mu.Lock()
	ps := make([]*Profile, 0, len(m.profiles))
	for _, p := range m.profiles {
		ps = append(ps, p)
	}
	m.mu.Unlock()
	for _, p := range ps {
		p.mu.Lock()
		p.closeLocked()
		p.mu.Unlock()
	}
}

func (m *Manager) connectorList() []plug.Connector {
	out := make([]plug.Connector, 0, len(m.connectors))
	for _, c := range m.connectors {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

func validName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// ---- trạng thái / bảo vệ ----

type Status struct {
	Name      string `json:"name"`
	Connector string `json:"connector"`
	Open      bool   `json:"open"`
	LoggingIn bool   `json:"logging_in"`
	Tripped   string `json:"tripped"`
	LastUsed  string `json:"last_used"`
	Hits1m    int    `json:"requests_last_minute"`
	RatePerMn int    `json:"rate_per_min"`
	MCP       string `json:"mcp"`
}

func (p *Profile) status() Status {
	p.smu.Lock()
	defer p.smu.Unlock()
	s := Status{Name: p.Name, Connector: p.Cfg.Connector, Open: p.open, LoggingIn: p.loggingIn,
		Tripped: p.tripped, Hits1m: len(p.recent()), RatePerMn: p.Cfg.RatePerMin, MCP: "/mcp/" + p.Name}
	if !p.last.IsZero() {
		s.LastUsed = p.last.Format(time.RFC3339)
	}
	return s
}

func (p *Profile) recent() []time.Time { // gọi khi đang giữ smu
	cut := time.Now().Add(-time.Minute)
	i := 0
	for i < len(p.hits) && p.hits[i].Before(cut) {
		i++
	}
	p.hits = p.hits[i:]
	return p.hits
}

// admit kiểm tra cầu dao và giới hạn tốc độ; lỗi trả kèm mã HTTP.
func (p *Profile) admit() (int, error) {
	p.smu.Lock()
	defer p.smu.Unlock()
	if p.loggingIn {
		return 409, fmt.Errorf("đang đăng nhập, thử lại sau")
	}
	if p.tripped != "" {
		return 409, fmt.Errorf("cầu dao đã nhảy (%s): đăng nhập lại hoặc bỏ cảnh báo trên trang quản lý", p.tripped)
	}
	if len(p.recent()) >= p.Cfg.RatePerMin {
		return 429, fmt.Errorf("vượt %d lời gọi/phút", p.Cfg.RatePerMin)
	}
	p.hits = append(p.hits, time.Now())
	p.last = time.Now()
	return 0, nil
}

// trip: không retry ở bất kỳ tầng nào, chỉ người dùng mới reset được.
// ponytail: chỉ giữ trong bộ nhớ; restart webplug là reset, lưu xuống đĩa nếu cần.
func (p *Profile) trip(reason string) {
	p.smu.Lock()
	p.tripped = reason
	p.smu.Unlock()
}

func (p *Profile) reset() {
	p.smu.Lock()
	p.tripped = ""
	p.smu.Unlock()
}

// ---- trình duyệt ----

func (p *Profile) launch(headless bool) error {
	ctx, err := p.m.pw.Firefox.LaunchPersistentContext(p.m.profileDir(p.Name), pw.BrowserTypeLaunchPersistentContextOptions{
		ExecutablePath: pw.String(p.m.camoufox),
		Headless:       pw.Bool(headless),
	})
	if err != nil {
		return err
	}
	page, err := ctx.NewPage()
	if err != nil {
		ctx.Close()
		return err
	}
	p.ctx, p.page = ctx, page
	p.smu.Lock()
	p.open = true
	p.smu.Unlock()
	if _, err := page.Goto(p.conn.StartURL(), pw.PageGotoOptions{WaitUntil: pw.WaitUntilStateDomcontentloaded}); err != nil {
		p.closeLocked()
		return err
	}
	return nil
}

func (p *Profile) loggedIn() bool {
	v, err := p.page.Evaluate("(async()=>{return !!(" + p.conn.LoggedInJS() + ")})()")
	b, _ := v.(bool)
	return err == nil && b
}

// ensure mở trình duyệt headless nếu cần và đặt lại đồng hồ rảnh; gọi khi đang giữ p.mu.
func (p *Profile) ensure() (int, error) {
	if p.ctx == nil {
		if err := p.launch(true); err != nil {
			return 502, err
		}
		if !p.loggedIn() {
			p.closeLocked()
			p.trip("chưa đăng nhập hoặc phiên hết hạn")
			return 401, fmt.Errorf("chưa đăng nhập: bấm Đăng nhập trên trang quản lý")
		}
	}
	if p.idle != nil {
		p.idle.Stop()
	}
	p.idle = time.AfterFunc(time.Duration(p.Cfg.IdleMinutes)*time.Minute, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.closeLocked()
	})
	return 0, nil
}

// closeLocked đóng giống người dùng rời trang: về about:blank, chờ ngắn rồi mới đóng.
func (p *Profile) closeLocked() {
	if p.idle != nil {
		p.idle.Stop()
		p.idle = nil
	}
	if p.ctx != nil {
		if p.page != nil {
			p.page.Goto("about:blank")
			time.Sleep(500 * time.Millisecond)
		}
		p.ctx.Close()
	}
	p.ctx, p.page = nil, nil
	p.smu.Lock()
	p.open = false
	p.smu.Unlock()
}

// login mở cửa sổ có giao diện để người dùng tự đăng nhập, tự đóng khi LoggedInJS đúng.
func (p *Profile) login() error {
	p.smu.Lock()
	if p.loggingIn {
		p.smu.Unlock()
		return fmt.Errorf("đang đăng nhập rồi")
	}
	p.loggingIn = true
	p.smu.Unlock()
	go func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		defer func() {
			p.smu.Lock()
			p.loggingIn = false
			p.smu.Unlock()
		}()
		p.closeLocked()
		if err := p.launch(false); err != nil {
			fmt.Fprintln(os.Stderr, "login", p.Name, "lỗi:", err)
			return
		}
		for end := time.Now().Add(10 * time.Minute); time.Now().Before(end); time.Sleep(2 * time.Second) {
			if p.page == nil || p.page.IsClosed() { // người dùng tự đóng cửa sổ
				break
			}
			if p.loggedIn() {
				p.reset()
				break
			}
		}
		p.closeLocked()
	}()
	return nil
}

// ---- plug.Session: thứ connector nhìn thấy ----

// do chạy một thao tác trên trang: cầu dao + tốc độ trước, khóa trình duyệt, đúng một lần, không retry.
func (p *Profile) do(op func() (any, error)) (any, int, error) {
	if code, err := p.admit(); err != nil {
		return nil, code, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if code, err := p.ensure(); err != nil {
		return nil, code, err
	}
	out, err := op()
	if err != nil {
		return nil, 502, err
	}
	if fr, ok := out.(plug.FetchRes); ok { // phiên chết thì dừng hẳn, không để ai gọi tiếp
		if fr.Status == 401 || fr.Status == 403 {
			p.trip(fmt.Sprintf("HTTP %d", fr.Status))
		}
		for _, s := range p.conn.TripBody() {
			if s != "" && strings.Contains(fr.Body, s) {
				p.trip("response chứa " + s)
				break
			}
		}
	}
	return out, 0, nil
}

type session struct{ p *Profile }

func (s session) Eval(expr string) (any, error) {
	v, _, err := s.p.do(func() (any, error) {
		return s.p.page.Evaluate("(async()=>{return (" + expr + ")})()")
	})
	return v, err
}

// Fetch gọi từ trong trang: cookie, TLS, UA đều là của trình duyệt thật.
func (s session) Fetch(in plug.FetchReq) (plug.FetchRes, error) {
	if in.Method == "" {
		in.Method = "GET"
	}
	hdr := map[string]any{} // playwright-go chỉ tuần tự hóa được map[string]any
	for k, v := range in.Headers {
		hdr[k] = v
	}
	v, _, err := s.p.do(func() (any, error) {
		v, err := s.p.page.Evaluate(`async ([url, method, headers, body]) => {
			const r = await fetch(url, {method, headers, body: body || undefined, credentials: 'include'});
			return {status: r.status, body: await r.text()};
		}`, []any{in.URL, in.Method, hdr, in.Body})
		if err != nil {
			return nil, err
		}
		m, _ := v.(map[string]any)
		body, _ := m["body"].(string)
		return plug.FetchRes{Status: toInt(m["status"]), Body: body}, nil
	})
	if err != nil {
		return plug.FetchRes{}, err
	}
	return v.(plug.FetchRes), nil
}

// toInt: playwright-go trả số JS là int hoặc float64 tùy giá trị.
func toInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}

// toolList tạo bộ tool của connector một lần cho mỗi tài khoản (connector giữ cache riêng của nó).
func (p *Profile) toolList() []plug.Tool {
	p.smu.Lock()
	defer p.smu.Unlock()
	if p.tools == nil {
		p.tools = p.conn.Tools(session{p})
	}
	return p.tools
}
