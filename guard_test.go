package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chavisnguyen/webplug/plug"
)

func TestGuard(t *testing.T) {
	p := &Profile{Name: "t", Cfg: Config{RatePerMin: 2}}
	for i := 0; i < 2; i++ {
		if code, err := p.admit(); err != nil {
			t.Fatalf("lần %d phải qua, nhận %d %v", i, code, err)
		}
	}
	if code, _ := p.admit(); code != 429 {
		t.Fatalf("lần 3 phải bị 429, nhận %d", code)
	}
	p.hits = nil
	p.trip("test")
	if code, _ := p.admit(); code != 409 {
		t.Fatalf("cầu dao nhảy phải 409, nhận %d", code)
	}
	p.reset()
	if code, err := p.admit(); err != nil {
		t.Fatalf("sau reset phải qua, nhận %d %v", code, err)
	}
}

func TestToInt(t *testing.T) {
	if toInt(200) != 200 || toInt(float64(403)) != 403 || toInt("x") != 0 {
		t.Fatal("toInt sai")
	}
}

type dummy struct{}

func (dummy) ID() string         { return "dummy" }
func (dummy) Name() string       { return "Dummy" }
func (dummy) StartURL() string   { return "about:blank" }
func (dummy) LoggedInJS() string { return "true" }
func (dummy) TripBody() []string { return nil }
func (dummy) Tools(plug.Session) []plug.Tool {
	return []plug.Tool{{Name: "hello", InputSchema: map[string]any{"type": "object"},
		Handler: func(map[string]any) (string, error) { return "hi", nil }}}
}

// Tài khoản tạo qua Manager có đường /mcp/<tên> riêng; tên lạ 404; Host lạ và Content-Type sai bị chặn.
func TestAccountsAndRouting(t *testing.T) {
	m := &Manager{dir: t.TempDir(), connectors: map[string]plug.Connector{"dummy": dummy{}}, profiles: map[string]*Profile{}}
	if _, err := m.create("dummy", "Bad Name"); err == nil {
		t.Fatal("tên sai phải bị từ chối")
	}
	p, err := m.create("dummy", "a")
	if err != nil || p.Name != "dummy-a" {
		t.Fatalf("phải tạo dummy-a, nhận %v %v", p, err)
	}
	if _, err := m.create("dummy", "dummy-a"); err == nil {
		t.Fatal("trùng tên phải bị từ chối")
	}
	h := m.routes("tok")
	post := func(path, host, ctype string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		r.Host = host
		r.Header.Set("Content-Type", ctype)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := post("/mcp/dummy-a", "127.0.0.1:3030", "application/json"); w.Code != 200 || !strings.Contains(w.Body.String(), `"hello"`) {
		t.Fatalf("tools/list phải có hello: %d %s", w.Code, w.Body.String())
	}
	if w := post("/mcp/nope", "127.0.0.1:3030", "application/json"); w.Code != http.StatusNotFound {
		t.Fatalf("tài khoản lạ phải 404, nhận %d", w.Code)
	}
	if w := post("/mcp/dummy-a", "evil.example.com", "application/json"); w.Code != http.StatusForbidden {
		t.Fatalf("Host lạ phải 403, nhận %d", w.Code)
	}
	if w := post("/mcp/dummy-a", "127.0.0.1:3030", "text/plain"); w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain phải 415, nhận %d", w.Code)
	}
	if err := m.remove("dummy-a"); err != nil || m.get("dummy-a") != nil {
		t.Fatalf("phải xóa được: %v", err)
	}
}
