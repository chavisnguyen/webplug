// Package api is the HTTP layer: the web UI, the /v1 management API, and MCP at /mcp/<account>.
package api

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"strings"

	"github.com/chavisnguyen/webplug/internal/account"
	"github.com/chavisnguyen/webplug/internal/mcp"
)

type Server struct {
	Accounts *account.Registry
	UI       fs.FS  // the built UI
	Token    string // protects /v1; the web UI picks it up itself when opened from loopback
}

func (s *Server) Handler() http.Handler {
	index, _ := fs.ReadFile(s.UI, "index.html")
	mux := http.NewServeMux()

	// The web UI picks up the token itself so the user never types it. Safe because: (1) it is only embedded when Host is
	// loopback (blocks DNS rebinding), and (2) browsers do not let other web pages read this response.
	mux.Handle("GET /{$}", loopback(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/html; charset=utf-8")
		w.Header().Set("cache-control", "no-store")
		// No framing: a foreign page could otherwise overlay this UI and trick a click on "Allow write access".
		w.Header().Set("content-security-policy", "frame-ancestors 'none'")
		w.Header().Set("x-frame-options", "DENY")
		tokJSON, _ := json.Marshal(s.Token)
		w.Write(bytes.Replace(index, []byte(`"__WEBPLUG_TOKEN__"`), tokJSON, 1))
	})))
	mux.Handle("GET /assets/", loopback(http.FileServerFS(s.UI)))
	mux.Handle("GET /healthz", loopback(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]any{"ok": true})
	})))

	// MCP: no token needed (MCP clients don't send one), but only a loopback Host and JSON are accepted.
	mux.Handle("/mcp/{name}", loopback(http.HandlerFunc(s.serveMCP)))
	mux.Handle("/mcp", loopback(http.HandlerFunc(s.serveAllMCP)))

	mux.Handle("/v1/", loopback(s.bearer(s.manage())))
	return mux
}

func (s *Server) serveMCP(w http.ResponseWriter, r *http.Request) {
	a := s.Accounts.Get(r.PathValue("name"))
	if a == nil {
		http.Error(w, "no account "+r.PathValue("name"), http.StatusNotFound)
		return
	}
	mcp.Serve(w, r, a.Tools())
}

// serveAllMCP serves the unified MCP Tool Router at /mcp.
// ?accounts=a,b selects a subset of accounts; ?connectors=slack selects by connector; empty means all.
// An unknown account name in ?accounts is a 404, never silently ignored.
func (s *Server) serveAllMCP(w http.ResponseWriter, r *http.Request) {
	var accs []*account.Account
	if q := strings.TrimSpace(r.URL.Query().Get("accounts")); q != "" {
		for _, name := range strings.Split(q, ",") {
			a := s.Accounts.Get(strings.TrimSpace(name))
			if a == nil {
				http.Error(w, "no account "+name, http.StatusNotFound)
				return
			}
			accs = append(accs, a)
		}
	} else {
		accs = s.Accounts.All()
	}
	var connFilter map[string]bool
	if cq := strings.TrimSpace(r.URL.Query().Get("connectors")); cq != "" {
		connFilter = map[string]bool{}
		for _, c := range strings.Split(cq, ",") {
			if c = strings.TrimSpace(c); c != "" {
				connFilter[c] = true
			}
		}
	}
	routerAccs := make([]mcp.RouterAccount, 0, len(accs))
	for _, a := range accs {
		if connFilter != nil && !connFilter[a.Connector()] {
			continue
		}
		st := a.Status()
		routerAccs = append(routerAccs, mcp.RouterAccount{
			Name:      a.Name,
			Connector: st.Connector,
			Session:   st.Session,
			Mode:      st.Mode,
			Tripped:   st.Tripped,
			Tools:     a.Tools(),
		})
	}
	mcp.ServeRouter(w, r, routerAccs)
}

// manage is the management API the web UI uses.
func (s *Server) manage() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/export", s.exportSessions)
	mux.HandleFunc("POST /v1/import", s.importSessions)
	mux.HandleFunc("GET /v1/connectors", s.listConnectors)
	mux.HandleFunc("POST /v1/connectors/{id}/accounts", s.createAccount)
	mux.HandleFunc("DELETE /v1/profiles/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Accounts.Remove(r.PathValue("name")); err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /v1/profiles/{name}/login", s.withAccount(func(w http.ResponseWriter, r *http.Request, a *account.Account) {
		if err := a.Login(); err != nil {
			fail(w, err)
			return
		}
		reply(w, 202, a.Status())
	}))
	mux.HandleFunc("POST /v1/profiles/{name}/check", s.withAccount(func(w http.ResponseWriter, r *http.Request, a *account.Account) {
		go a.Check() // takes several seconds; the UI polls the status
		reply(w, 202, a.Status())
	}))
	mux.HandleFunc("POST /v1/profiles/{name}/reset", s.withAccount(func(w http.ResponseWriter, r *http.Request, a *account.Account) {
		a.Reset()
		reply(w, 200, a.Status())
	}))
	mux.HandleFunc("POST /v1/profiles/{name}/mode", s.withAccount(func(w http.ResponseWriter, r *http.Request, a *account.Account) {
		var in struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
			reply(w, 400, map[string]string{"error": "invalid JSON"})
			return
		}
		if err := a.SetMode(in.Mode); err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, a.Status())
	}))
	mux.HandleFunc("POST /v1/profiles/{name}/close", s.withAccount(func(w http.ResponseWriter, r *http.Request, a *account.Account) {
		a.Close()
		reply(w, 200, a.Status())
	}))
	mux.HandleFunc("GET /v1/profiles/{name}/screenshot", s.withAccount(func(w http.ResponseWriter, r *http.Request, a *account.Account) {
		b, err := a.Screenshot()
		if err != nil {
			fail(w, err)
			return
		}
		w.Header().Set("content-type", "image/png")
		w.Write(b)
	}))
	return mux
}

// SessionFile is what `webplug export` writes and `webplug import` reads: the logged-in sessions, so another
// machine can use the same accounts without logging in again. It is as sensitive as a password.
type SessionFile struct {
	Version  int              `json:"version"`
	Accounts []SessionAccount `json:"accounts"`
	Skipped  []SessionSkipped `json:"skipped,omitempty"`
}

type SessionAccount struct {
	Name      string          `json:"name"`
	Connector string          `json:"connector"`
	State     json.RawMessage `json:"state"` // cookies + local storage
}

type SessionSkipped struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type ImportResult struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func (s *Server) exportSessions(w http.ResponseWriter, r *http.Request) {
	out := SessionFile{Version: 1, Accounts: []SessionAccount{}}
	for _, a := range s.Accounts.All() {
		if a.Status().Session != account.SessionLoggedIn {
			out.Skipped = append(out.Skipped, SessionSkipped{a.Name, "not logged in"})
			continue
		}
		state, err := a.ExportState()
		if err != nil {
			out.Skipped = append(out.Skipped, SessionSkipped{a.Name, err.Error()})
			continue
		}
		out.Accounts = append(out.Accounts, SessionAccount{Name: a.Name, Connector: a.Connector(), State: state})
	}
	reply(w, 200, out)
}

func (s *Server) importSessions(w http.ResponseWriter, r *http.Request) {
	var in SessionFile
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&in); err != nil || in.Version != 1 {
		reply(w, 400, map[string]string{"error": "not a webplug session file (version 1)"})
		return
	}
	results := []ImportResult{}
	for _, e := range in.Accounts {
		res := ImportResult{Name: e.Name}
		a, err := s.Accounts.Ensure(e.Connector, e.Name)
		if err == nil {
			err = a.ImportState(e.State)
		}
		if err != nil {
			res.Error = err.Error()
		} else {
			res.OK = true
		}
		results = append(results, res)
	}
	reply(w, 200, results)
}

func (s *Server) listConnectors(w http.ResponseWriter, r *http.Request) {
	type connector struct {
		ID       string           `json:"id"`
		Name     string           `json:"name"`
		Accounts []account.Status `json:"accounts"`
	}
	out := []connector{}
	for _, c := range s.Accounts.Connectors() {
		cc := connector{ID: c.ID(), Name: c.Name(), Accounts: []account.Status{}}
		for _, a := range s.Accounts.AccountsOf(c.ID()) {
			cc.Accounts = append(cc.Accounts, a.Status())
		}
		out = append(out, cc)
	}
	reply(w, 200, out)
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		reply(w, 400, map[string]string{"error": "invalid JSON"})
		return
	}
	a, err := s.Accounts.Create(r.PathValue("id"), in.Name)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, 200, a.Status())
}

// withAccount looks up the account named in the path, then runs the handler.
func (s *Server) withAccount(h func(http.ResponseWriter, *http.Request, *account.Account)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a := s.Accounts.Get(r.PathValue("name"))
		if a == nil {
			reply(w, 404, map[string]string{"error": "no account " + r.PathValue("name")})
			return
		}
		h(w, r, a)
	}
}

// loopbackHost: Host must be 127.0.0.1, localhost or [::1]; a foreign domain pointing at your machine (DNS rebinding) is rejected.
func loopbackHost(r *http.Request) bool {
	h := r.Host
	if i := strings.LastIndex(h, ":"); i >= 0 && !strings.HasSuffix(h, "]") {
		h = h[:i]
	}
	return h == "127.0.0.1" || h == "localhost" || h == "[::1]"
}

func loopback(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r) {
			http.Error(w, "only reachable via 127.0.0.1 or localhost", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) bearer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) != 1 {
			reply(w, 401, map[string]string{"error": "missing or wrong token"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// fail replies with the HTTP status carried by account.Error (default 500).
func fail(w http.ResponseWriter, err error) {
	code := 500
	var ae *account.Error
	if errors.As(err, &ae) {
		code = ae.Code
	}
	reply(w, code, map[string]string{"error": err.Error()})
}
