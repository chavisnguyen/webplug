package main

import (
	"bytes"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
)

// Giao diện React build sẵn vào web/dist (make web) rồi nhúng vào binary.
//
//go:embed all:web/dist
var distFS embed.FS

const maxBody = 1 << 20

func (m *Manager) routes(token string) http.Handler {
	dist, _ := fs.Sub(distFS, "web/dist")
	index, _ := fs.ReadFile(dist, "index.html")
	mux := http.NewServeMux()

	// Trang quản lý tự nhận token để người dùng không phải gõ. An toàn vì: (1) chỉ nhúng khi Host là
	// loopback (chặn DNS rebinding), (2) trình duyệt không cho trang web khác đọc nội dung phản hồi này.
	mux.Handle("GET /{$}", loopback(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/html; charset=utf-8")
		w.Header().Set("cache-control", "no-store")
		w.Write(bytes.Replace(index, []byte("__WEBPLUG_TOKEN__"), []byte(token), 1))
	})))
	mux.Handle("GET /assets/", loopback(http.FileServerFS(dist)))

	// MCP: /mcp/<tài khoản>. Không cần token (client MCP không gửi), nhưng chỉ nhận Host loopback + JSON.
	mux.Handle("/mcp/{name}", loopback(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := m.get(r.PathValue("name"))
		if p == nil {
			http.Error(w, "không có tài khoản "+r.PathValue("name"), http.StatusNotFound)
			return
		}
		serveMCP(w, r, p.toolList())
	})))

	api := http.NewServeMux()
	api.HandleFunc("GET /v1/connectors", func(w http.ResponseWriter, r *http.Request) {
		type conn struct {
			ID       string   `json:"id"`
			Name     string   `json:"name"`
			Accounts []Status `json:"accounts"`
		}
		out := []conn{}
		for _, c := range m.connectorList() {
			cc := conn{ID: c.ID(), Name: c.Name(), Accounts: []Status{}}
			m.mu.Lock()
			for _, p := range m.profiles {
				if p.Cfg.Connector == c.ID() {
					cc.Accounts = append(cc.Accounts, p.status())
				}
			}
			m.mu.Unlock()
			out = append(out, cc)
		}
		reply(w, 200, out)
	})
	api.HandleFunc("POST /v1/connectors/{id}/accounts", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name string `json:"name"`
		}
		if !decode(w, r, &in) {
			return
		}
		p, err := m.create(r.PathValue("id"), in.Name)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		reply(w, 200, p.status())
	})
	// mọi lệnh theo tài khoản: tra tài khoản trước, rồi chạy
	with := func(h func(http.ResponseWriter, *http.Request, *Profile)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			p := m.get(r.PathValue("name"))
			if p == nil {
				fail(w, 404, "không có tài khoản "+r.PathValue("name"))
				return
			}
			h(w, r, p)
		}
	}
	api.HandleFunc("DELETE /v1/profiles/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := m.remove(r.PathValue("name")); err != nil {
			fail(w, 404, err.Error())
			return
		}
		reply(w, 200, map[string]bool{"ok": true})
	})
	api.HandleFunc("POST /v1/profiles/{name}/login", with(func(w http.ResponseWriter, r *http.Request, p *Profile) {
		if err := p.login(); err != nil {
			fail(w, 409, err.Error())
			return
		}
		reply(w, 202, p.status())
	}))
	api.HandleFunc("POST /v1/profiles/{name}/reset", with(func(w http.ResponseWriter, r *http.Request, p *Profile) {
		p.reset()
		reply(w, 200, p.status())
	}))
	api.HandleFunc("POST /v1/profiles/{name}/close", with(func(w http.ResponseWriter, r *http.Request, p *Profile) {
		p.mu.Lock()
		p.closeLocked()
		p.mu.Unlock()
		reply(w, 200, p.status())
	}))
	api.HandleFunc("GET /v1/profiles/{name}/screenshot", with(func(w http.ResponseWriter, r *http.Request, p *Profile) {
		p.smu.Lock()
		open := p.open
		p.smu.Unlock()
		if !open {
			fail(w, 409, "trình duyệt đang đóng; không mở chỉ để chụp ảnh")
			return
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.page == nil {
			fail(w, 409, "trình duyệt đang đóng")
			return
		}
		b, err := p.page.Screenshot()
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		w.Header().Set("content-type", "image/png")
		w.Write(b)
	}))

	mux.Handle("/v1/", loopback(auth(token, api)))
	return mux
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

func auth(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			fail(w, 401, "thiếu hoặc sai token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v); err != nil {
		fail(w, 400, "JSON không hợp lệ: "+err.Error())
		return false
	}
	return true
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	reply(w, code, map[string]string{"error": msg})
}
