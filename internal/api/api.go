// Package api là lớp HTTP: trang quản lý, API quản lý /v1, và MCP tại /mcp/<tài khoản>.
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
	"github.com/chavisnguyen/webplug/plug"
)

type Server struct {
	Accounts *account.Registry
	UI       fs.FS  // giao diện đã build
	Token    string // bảo vệ /v1; trang quản lý tự nhận token khi mở từ loopback
}

func (s *Server) Handler() http.Handler {
	index, _ := fs.ReadFile(s.UI, "index.html")
	mux := http.NewServeMux()

	// Trang quản lý tự nhận token để người dùng không phải gõ. An toàn vì: (1) chỉ nhúng khi Host là
	// loopback (chặn DNS rebinding), (2) trình duyệt không cho trang web khác đọc nội dung phản hồi này.
	mux.Handle("GET /{$}", loopback(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/html; charset=utf-8")
		w.Header().Set("cache-control", "no-store")
		w.Write(bytes.Replace(index, []byte("__WEBPLUG_TOKEN__"), []byte(s.Token), 1))
	})))
	mux.Handle("GET /assets/", loopback(http.FileServerFS(s.UI)))

	// MCP: không cần token (client MCP không gửi), nhưng chỉ nhận Host loopback + JSON.
	mux.Handle("/mcp/{name}", loopback(http.HandlerFunc(s.serveMCP)))
	mux.Handle("/mcp", loopback(http.HandlerFunc(s.serveAllMCP)))

	mux.Handle("/v1/", loopback(s.bearer(s.manage())))
	return mux
}

func (s *Server) serveMCP(w http.ResponseWriter, r *http.Request) {
	a := s.Accounts.Get(r.PathValue("name"))
	if a == nil {
		http.Error(w, "không có tài khoản "+r.PathValue("name"), http.StatusNotFound)
		return
	}
	mcp.Serve(w, r, a.Tools())
}

// serveAllMCP gộp tool của nhiều tài khoản vào một MCP. Tên tool có tiền tố tài khoản
// (slack-mm__conversations_history) nên AI luôn biết mình đang gọi tài khoản nào.
// ?accounts=a,b chọn tập tài khoản; bỏ trống là tất cả. Tên lạ trong danh sách thì 404, không lờ đi.
func (s *Server) serveAllMCP(w http.ResponseWriter, r *http.Request) {
	var accs []*account.Account
	if q := strings.TrimSpace(r.URL.Query().Get("accounts")); q != "" {
		for _, name := range strings.Split(q, ",") {
			a := s.Accounts.Get(strings.TrimSpace(name))
			if a == nil {
				http.Error(w, "không có tài khoản "+name, http.StatusNotFound)
				return
			}
			accs = append(accs, a)
		}
	} else {
		accs = s.Accounts.All()
	}
	var tools []plug.Tool
	for _, a := range accs {
		for _, t := range a.Tools() {
			t.Name = a.Name + "__" + t.Name
			t.Description = "[" + a.Name + "] " + t.Description
			tools = append(tools, t)
		}
	}
	mcp.Serve(w, r, tools)
}

// manage là API quản lý mà trang web dùng.
func (s *Server) manage() http.Handler {
	mux := http.NewServeMux()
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
	mux.HandleFunc("POST /v1/profiles/{name}/reset", s.withAccount(func(w http.ResponseWriter, r *http.Request, a *account.Account) {
		a.Reset()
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
		reply(w, 400, map[string]string{"error": "JSON không hợp lệ"})
		return
	}
	a, err := s.Accounts.Create(r.PathValue("id"), in.Name)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, 200, a.Status())
}

// withAccount tra tài khoản theo tên trong đường dẫn rồi chạy handler.
func (s *Server) withAccount(h func(http.ResponseWriter, *http.Request, *account.Account)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a := s.Accounts.Get(r.PathValue("name"))
		if a == nil {
			reply(w, 404, map[string]string{"error": "không có tài khoản " + r.PathValue("name")})
			return
		}
		h(w, r, a)
	}
}

// loopbackHost: Host phải là 127.0.0.1, localhost hoặc [::1]; tên miền lạ trỏ về máy bạn (DNS rebinding) bị loại.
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
			http.Error(w, "chỉ truy cập qua 127.0.0.1 hoặc localhost", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) bearer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) != 1 {
			reply(w, 401, map[string]string{"error": "thiếu hoặc sai token"})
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

// fail trả lỗi với mã HTTP lấy từ account.Error (mặc định 500).
func fail(w http.ResponseWriter, err error) {
	code := 500
	var ae *account.Error
	if errors.As(err, &ae) {
		code = ae.Code
	}
	reply(w, code, map[string]string{"error": err.Error()})
}
