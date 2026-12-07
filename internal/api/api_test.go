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
func (dummy) LightURL() string   { return "about:blank" }
func (dummy) LoggedInJS() string { return "true" }
func (dummy) TripBody() []string { return nil }
func (dummy) Tools(plug.Session) []plug.Tool {
	return []plug.Tool{
		{Name: "hello", ReadOnly: true, InputSchema: map[string]any{"type": "object"},
			Handler: func(map[string]any) (string, error) { return "hi", nil }},
		{Name: "post", ReadOnly: false, InputSchema: map[string]any{"type": "object"},
			Handler: func(map[string]any) (string, error) { return "posted", nil }},
	}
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
		t.Fatalf("the page must embed the token: %s", w.Body.String())
	} else if !strings.Contains(w.Header().Get("content-security-policy"), "frame-ancestors 'none'") {
		t.Fatal("the page holding the token must refuse to be framed")
	}
	if w := do(h, "GET", "/", "evil.example.com", nil, ""); w.Code != 403 {
		t.Fatalf("a foreign Host should be 403, got %d", w.Code)
	}
	if w := do(h, "GET", "/healthz", local, nil, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("/healthz must return 200 ok on loopback: %d %s", w.Code, w.Body.String())
	}
	if w := do(h, "GET", "/healthz", "evil.example.com", nil, ""); w.Code != 403 {
		t.Fatalf("/healthz must reject foreign Host: %d", w.Code)
	}
}

func TestManageAPI(t *testing.T) {
	h := newServer(t)
	if w := do(h, "GET", "/v1/connectors", local, nil, ""); w.Code != 401 {
		t.Fatalf("no token should be 401, got %d", w.Code)
	}
	if w := do(h, "GET", "/v1/connectors", "evil.example.com", auth, ""); w.Code != 403 {
		t.Fatalf("a foreign Host should be 403 even with a token, got %d", w.Code)
	}
	if w := do(h, "POST", "/v1/connectors/dummy/accounts", local, auth, `{"name":"a"}`); w.Code != 200 {
		t.Fatalf("create account: %d %s", w.Code, w.Body.String())
	}
	if w := do(h, "POST", "/v1/connectors/dummy/accounts", local, auth, `{"name":"a"}`); w.Code != 409 {
		t.Fatalf("a duplicate name should be 409, got %d", w.Code)
	}
	if w := do(h, "POST", "/v1/connectors/dummy/accounts", local, auth, `{"name":"Bad Name"}`); w.Code != 400 {
		t.Fatalf("a bad name should be 400, got %d", w.Code)
	}
	w := do(h, "GET", "/v1/connectors", local, auth, "")
	if !strings.Contains(w.Body.String(), `"dummy-a"`) {
		t.Fatalf("the list must contain dummy-a: %s", w.Body.String())
	}
	if w := do(h, "POST", "/v1/profiles/dummy-a/check", local, auth, ""); w.Code != 202 {
		t.Fatalf("check should be 202, got %d", w.Code)
	}
	if w := do(h, "POST", "/v1/profiles/nope/check", local, auth, ""); w.Code != 404 {
		t.Fatalf("check on an unknown account should be 404, got %d", w.Code)
	}
	if w := do(h, "POST", "/v1/profiles/nope/reset", local, auth, ""); w.Code != 404 {
		t.Fatalf("an unknown account should be 404, got %d", w.Code)
	}
	if w := do(h, "POST", "/v1/profiles/dummy-a/mode", local, auth, `{"mode":"read_write"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"read_write"`) {
		t.Fatalf("mode update should succeed: %d %s", w.Code, w.Body.String())
	}
	if w := do(h, "POST", "/v1/profiles/dummy-a/mode", local, auth, `{"mode":"bad"}`); w.Code != 400 {
		t.Fatalf("bad mode should be 400, got %d", w.Code)
	}
	if w := do(h, "DELETE", "/v1/profiles/dummy-a", local, auth, ""); w.Code != 200 {
		t.Fatalf("delete: %d", w.Code)
	}
}

func TestMCPRouting(t *testing.T) {
	h := newServer(t)
	do(h, "POST", "/v1/connectors/dummy/accounts", local, auth, `{"name":"a"}`)
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	if w := do(h, "POST", "/mcp/dummy-a", local, js, list); w.Code != 200 || !strings.Contains(w.Body.String(), `"hello"`) {
		t.Fatalf("tools/list must contain hello: %d %s", w.Code, w.Body.String())
	}
	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"hello","arguments":{}}}`
	if w := do(h, "POST", "/mcp/dummy-a", local, js, call); !strings.Contains(w.Body.String(), `"hi"`) {
		t.Fatalf("tools/call must return hi: %s", w.Body.String())
	}
	if w := do(h, "POST", "/mcp/nope", local, js, list); w.Code != 404 {
		t.Fatalf("an unknown account should be 404, got %d", w.Code)
	}
	if w := do(h, "POST", "/mcp/dummy-a", "evil.example.com", js, list); w.Code != 403 {
		t.Fatalf("a foreign Host should be 403, got %d", w.Code)
	}
	if w := do(h, "POST", "/mcp/dummy-a", local, map[string]string{"Content-Type": "text/plain"}, list); w.Code != 415 {
		t.Fatalf("text/plain should be 415, got %d", w.Code)
	}
	if w := do(h, "POST", "/mcp/dummy-a", local, js, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`); w.Header().Get("Mcp-Session-Id") == "" {
		t.Fatal("initialize must return Mcp-Session-Id")
	}
	if w := do(h, "POST", "/mcp/dummy-a", local, js, `{"jsonrpc":"2.0","id":null,"method":"notifications/initialized"}`); w.Code != 202 {
		t.Fatalf("notification with id:null must be 202, got %d %s", w.Code, w.Body.String())
	}
}

func TestMCPRouter(t *testing.T) {
	h := newServer(t)
	for _, n := range []string{"a", "b"} {
		do(h, "POST", "/v1/connectors/dummy/accounts", local, auth, `{"name":"`+n+`"}`)
	}
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

	w := do(h, "POST", "/mcp", local, js, list)
	if strings.Contains(w.Body.String(), `"required":null`) {
		t.Fatalf("/mcp tools/list must not serialize nil required slice: %s", w.Body.String())
	}
	for _, want := range []string{`"list_accounts"`, `"search_tools"`, `"execute_tool"`, `"readOnlyHint":true`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("/mcp router must expose %s: %s", want, w.Body.String())
		}
	}

	listAcc := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_accounts","arguments":{}}}`
	if w := do(h, "POST", "/mcp", local, js, listAcc); !strings.Contains(w.Body.String(), "dummy-a") || !strings.Contains(w.Body.String(), "dummy-b") {
		t.Fatalf("list_accounts must list both accounts: %s", w.Body.String())
	}

	search := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_tools","arguments":{"account":"dummy-b","query":"post"}}}`
	w = do(h, "POST", "/mcp", local, js, search)
	if !strings.Contains(w.Body.String(), "dummy-b") || !strings.Contains(w.Body.String(), "post") || strings.Contains(w.Body.String(), "dummy-a") {
		t.Fatalf("search_tools must filter to dummy-b post: %s", w.Body.String())
	}

	execRead := `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"execute_tool","arguments":{"account":"dummy-b","tool":"hello","arguments":{}}}}`
	if w := do(h, "POST", "/mcp", local, js, execRead); !strings.Contains(w.Body.String(), `"hi"`) || strings.Contains(w.Body.String(), `"isError":true`) {
		t.Fatalf("execute_tool read must succeed: %s", w.Body.String())
	}

	execWriteBlocked := `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"execute_tool","arguments":{"account":"dummy-b","tool":"post","arguments":{}}}}`
	if w := do(h, "POST", "/mcp", local, js, execWriteBlocked); !strings.Contains(w.Body.String(), `"isError":true`) || !strings.Contains(w.Body.String(), "read_only") {
		t.Fatalf("execute_tool write must be blocked in read_only mode: %s", w.Body.String())
	}

	do(h, "POST", "/v1/profiles/dummy-b/mode", local, auth, `{"mode":"read_write"}`)
	if w := do(h, "POST", "/mcp", local, js, execWriteBlocked); !strings.Contains(w.Body.String(), `"posted"`) || strings.Contains(w.Body.String(), `"isError":true`) {
		t.Fatalf("execute_tool write must succeed after switching to read_write: %s", w.Body.String())
	}

	w = do(h, "POST", "/mcp?accounts=dummy-a", local, js, listAcc)
	if !strings.Contains(w.Body.String(), "dummy-a") || strings.Contains(w.Body.String(), "dummy-b") {
		t.Fatalf("?accounts=dummy-a must contain only account a: %s", w.Body.String())
	}
	if w := do(h, "POST", "/mcp?accounts=dummy-a,nope", local, js, list); w.Code != 404 {
		t.Fatalf("an unknown name in accounts should be 404, got %d", w.Code)
	}
	if w := do(h, "POST", "/mcp", "evil.example.com", js, list); w.Code != 403 {
		t.Fatalf("a foreign Host should be 403, got %d", w.Code)
	}
}

func TestExportAndImportSessions(t *testing.T) {
	h := newServer(t)
	file := `{"version":1,"accounts":[{"name":"dummy-a","connector":"dummy","state":{"cookies":[{"name":"d","value":"x"}],"origins":[]}}]}`

	w := do(h, "POST", "/v1/import", local, auth, file)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("import should succeed: %d %s", w.Code, w.Body.String())
	}
	w = do(h, "GET", "/v1/export", local, auth, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"dummy-a"`) || !strings.Contains(w.Body.String(), `"version":1`) {
		t.Fatalf("export should list the imported account: %d %s", w.Code, w.Body.String())
	}

	if w := do(h, "POST", "/v1/import", local, auth, `{"version":2}`); w.Code != 400 {
		t.Fatalf("an unknown file version should be 400, got %d", w.Code)
	}
	bad := `{"version":1,"accounts":[{"name":"nope-a","connector":"nope","state":{}}]}`
	if w := do(h, "POST", "/v1/import", local, auth, bad); !strings.Contains(w.Body.String(), `"ok":false`) {
		t.Fatalf("an unknown connector should be reported as failed: %s", w.Body.String())
	}
	if w := do(h, "GET", "/v1/export", local, nil, ""); w.Code != 401 {
		t.Fatalf("export needs the token, got %d", w.Code)
	}
	if w := do(h, "GET", "/v1/export", "evil.example.com", auth, ""); w.Code != 403 {
		t.Fatalf("export must be loopback-only, got %d", w.Code)
	}
}
