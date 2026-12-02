package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	pw "github.com/mxschmitt/playwright-go"
)

// Config là phần MCP tự đăng ký cho một profile; browserd không biết gì về site.
type Config struct {
	StartURL    string   `json:"start_url"`
	LoggedInJS  string   `json:"logged_in_js"` // biểu thức JS trả true khi đã đăng nhập
	IdleMinutes int      `json:"idle_minutes"` // tự đóng trình duyệt sau chừng này phút rảnh
	RatePerMin  int      `json:"rate_per_min"` // tối đa request/phút
	TripBody    []string `json:"trip_body"`    // chuỗi trong body response làm nhảy cầu dao (vd "invalid_auth")
}

func (c *Config) defaults() {
	if c.IdleMinutes <= 0 {
		c.IdleMinutes = 15
	}
	if c.RatePerMin <= 0 {
		c.RatePerMin = 30
	}
}

type Profile struct {
	Name string
	Cfg  Config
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
}

type Manager struct {
	dir      string // ~/.browserd
	camoufox string
	pw       *pw.Playwright
	mu       sync.Mutex
	profiles map[string]*Profile
}

func (m *Manager) profileDir(name string) string { return filepath.Join(m.dir, "profiles", name) }
func (m *Manager) cfgPath(name string) string    { return filepath.Join(m.dir, "profiles", name+".json") }

func (m *Manager) load() error {
	files, _ := filepath.Glob(filepath.Join(m.dir, "profiles", "*.json"))
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		var c Config
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &c) == nil {
			c.defaults()
			m.profiles[name] = &Profile{Name: name, Cfg: c, m: m}
		}
	}
	return nil
}

func (m *Manager) get(name string) *Profile {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.profiles[name]
}

func (m *Manager) put(name string, c Config) error {
	if !validName(name) {
		return fmt.Errorf("tên profile chỉ gồm a-z 0-9 - _")
	}
	c.defaults()
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := os.MkdirAll(filepath.Join(m.dir, "profiles"), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(m.cfgPath(name), b, 0o600); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.profiles[name]; p != nil {
		p.Cfg = c
	} else {
		m.profiles[name] = &Profile{Name: name, Cfg: c, m: m}
	}
	return nil
}

func (m *Manager) remove(name string) error {
	p := m.get(name)
	if p == nil {
		return fmt.Errorf("không có profile %q", name)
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
	Config    Config `json:"config"`
	Open      bool   `json:"open"`
	LoggingIn bool   `json:"logging_in"`
	Tripped   string `json:"tripped"`
	LastUsed  string `json:"last_used"`
	Hits1m    int    `json:"requests_last_minute"`
}

func (p *Profile) status() Status {
	p.smu.Lock()
	defer p.smu.Unlock()
	s := Status{Name: p.Name, Config: p.Cfg, Open: p.open, LoggingIn: p.loggingIn, Tripped: p.tripped, Hits1m: len(p.recent())}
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
		return 409, fmt.Errorf("cầu dao đã nhảy (%s): đăng nhập lại hoặc reset thủ công", p.tripped)
	}
	if len(p.recent()) >= p.Cfg.RatePerMin {
		return 429, fmt.Errorf("vượt %d request/phút", p.Cfg.RatePerMin)
	}
	p.hits = append(p.hits, time.Now())
	p.last = time.Now()
	return 0, nil
}

// trip: không retry ở bất kỳ tầng nào, chỉ người dùng mới reset được.
// ponytail: chỉ giữ trong bộ nhớ; restart browserd là reset, lưu xuống đĩa nếu cần.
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
	if _, err := page.Goto(p.Cfg.StartURL, pw.PageGotoOptions{WaitUntil: pw.WaitUntilStateDomcontentloaded}); err != nil {
		p.closeLocked()
		return err
	}
	return nil
}

func (p *Profile) loggedIn() bool {
	if p.Cfg.LoggedInJS == "" {
		return true
	}
	v, err := p.page.Evaluate("(async()=>{return !!(" + p.Cfg.LoggedInJS + ")})()")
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
			return 401, fmt.Errorf("chưa đăng nhập: dùng nút Đăng nhập trên trang quản lý")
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

// login mở cửa sổ có giao diện để người dùng tự đăng nhập, tự đóng khi logged_in_js đúng.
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
