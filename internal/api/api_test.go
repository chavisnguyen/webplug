package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/chavisnguyen/webplug/internal/account"
	"github.com/chavisnguyen/webplug/internal/browser/browsertest"
	"github.com/chavisnguyen/webplug/plug"
)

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

func newServer(t *testing.T) http.Handler {
	t.Helper()
	l := &browsertest.Launcher{Page: &browsertest.Page{OnEval: func(string, []any) (any, error) { return true, nil }}}
	reg, err := account.NewRegistry(account.FileStore{Root: t.TempDir()}, l, []plug.Connector{dummy{}})
	if err != nil {
		t.Fatal(err)
	}
	ui := fstest.MapFS{"index.html": {Data: []byte(`<script>window.__TOKEN__="__WEBPLUG_TOKEN__"</script>`)}}
	return (&Server{Accounts: reg, UI: ui, Token: "tok"}).Handler()
}

func do(h http.Handler, method, path, host string, hdr map[string]string, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = host
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

const local = "127.0.0.1:3030"

var js = map[string]string{"Content-Type": "application/json"}
var auth = map[string]string{"Authorization": "Bearer tok"}

func TestUIInjectsTokenOnlyOnLoopback(t *testing.T) {
	h := newServer(t)
	if w := do(h, "GET", "/", local, nil, ""); !strings.Contains(w.Body.String(), `"tok"`) {
		t.Fatalf("trang phải nhúng token: %s", w.Body.String())
	}
	if w := do(h, "GET", "/", "evil.example.com", nil, ""); w.Code != 403 {
		t.Fatalf("Host lạ phải 403, nhận %d", w.Code)
	}
}

func TestManageAPI(t *testing.T) {
	h := newServer(t)
	if w := do(h, "GET", "/v1/connectors", local, nil, ""); w.Code != 401 {
		t.Fatalf("không token phải 401, nhận %d", w.Code)
	}
	if w := do(h, "GET", "/v1/connectors", "evil.example.com", auth, ""); w.Code != 403 {
		t.Fatalf("Host lạ phải 403 dù có token, nhận %d", w.Code)
	}
	if w := do(h, "POST", "/v1/connectors/dummy/accounts", local, auth, `{"name":"a"}`); w.Code != 200 {
		t.Fatalf("tạo tài khoản: %d %s", w.Code, w.Body.String())
	}
	if w := do(h, "POST", "/v1/connectors/dummy/accounts", local, auth, `{"name":"a"}`); w.Code != 409 {
		t.Fatalf("trùng tên phải 409, nhận %d", w.Code)
	}
	if w := do(h, "POST", "/v1/connectors/dummy/accounts", local, auth, `{"name":"Bad Name"}`); w.Code != 400 {
		t.Fatalf("tên sai phải 400, nhận %d", w.Code)
	}
	w := do(h, "GET", "/v1/connectors", local, auth, "")
	if !strings.Contains(w.Body.String(), `"dummy-a"`) {
		t.Fatalf("danh sách phải có dummy-a: %s", w.Body.String())
	}
	if w := do(h, "POST", "/v1/profiles/nope/reset", local, auth, ""); w.Code != 404 {
		t.Fatalf("tài khoản lạ phải 404, nhận %d", w.Code)
	}
	if w := do(h, "DELETE", "/v1/profiles/dummy-a", local, auth, ""); w.Code != 200 {
		t.Fatalf("xóa: %d", w.Code)
	}
}

func TestMCPRouting(t *testing.T) {
	h := newServer(t)
	do(h, "POST", "/v1/connectors/dummy/accounts", local, auth, `{"name":"a"}`)
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	if w := do(h, "POST", "/mcp/dummy-a", local, js, list); w.Code != 200 || !strings.Contains(w.Body.String(), `"hello"`) {
		t.Fatalf("tools/list phải có hello: %d %s", w.Code, w.Body.String())
	}
	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"hello","arguments":{}}}`
	if w := do(h, "POST", "/mcp/dummy-a", local, js, call); !strings.Contains(w.Body.String(), `"hi"`) {
		t.Fatalf("tools/call phải trả hi: %s", w.Body.String())
	}
	if w := do(h, "POST", "/mcp/nope", local, js, list); w.Code != 404 {
		t.Fatalf("tài khoản lạ phải 404, nhận %d", w.Code)
	}
	if w := do(h, "POST", "/mcp/dummy-a", "evil.example.com", js, list); w.Code != 403 {
		t.Fatalf("Host lạ phải 403, nhận %d", w.Code)
	}
	if w := do(h, "POST", "/mcp/dummy-a", local, map[string]string{"Content-Type": "text/plain"}, list); w.Code != 415 {
		t.Fatalf("text/plain phải 415, nhận %d", w.Code)
	}
	if w := do(h, "POST", "/mcp/dummy-a", local, js, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`); w.Header().Get("Mcp-Session-Id") == "" {
		t.Fatal("initialize phải trả Mcp-Session-Id")
	}
}

func TestAggregatedMCP(t *testing.T) {
	h := newServer(t)
	for _, n := range []string{"a", "b"} {
		do(h, "POST", "/v1/connectors/dummy/accounts", local, auth, `{"name":"`+n+`"}`)
	}
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

	w := do(h, "POST", "/mcp", local, js, list)
	if !strings.Contains(w.Body.String(), `"dummy-a__hello"`) || !strings.Contains(w.Body.String(), `"dummy-b__hello"`) {
		t.Fatalf("/mcp phải gộp tool của cả hai tài khoản: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "[dummy-a]") {
		t.Fatalf("mô tả phải có tiền tố tài khoản: %s", w.Body.String())
	}

	w = do(h, "POST", "/mcp?accounts=dummy-a", local, js, list)
	if !strings.Contains(w.Body.String(), `"dummy-a__hello"`) || strings.Contains(w.Body.String(), "dummy-b") {
		t.Fatalf("?accounts=dummy-a chỉ được có tài khoản a: %s", w.Body.String())
	}

	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"dummy-b__hello","arguments":{}}}`
	if w := do(h, "POST", "/mcp", local, js, call); !strings.Contains(w.Body.String(), `"hi"`) {
		t.Fatalf("gọi tool có tiền tố phải chạy: %s", w.Body.String())
	}
	if w := do(h, "POST", "/mcp?accounts=dummy-a,nope", local, js, list); w.Code != 404 {
		t.Fatalf("tên lạ trong accounts phải 404, nhận %d", w.Code)
	}
	if w := do(h, "POST", "/mcp", "evil.example.com", js, list); w.Code != 403 {
		t.Fatalf("Host lạ phải 403, nhận %d", w.Code)
	}
}
