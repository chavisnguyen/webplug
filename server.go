package main

import (
	"bytes"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"net/http"
	"strings"
)

//go:embed ui.html
var uiHTML []byte

const maxBody = 8 << 20

func (m *Manager) routes(token string) http.Handler {
	mux := http.NewServeMux()
	// Trang quản lý tự nhận token để người dùng không phải gõ. An toàn vì: (1) chỉ nhúng khi Host là
	// loopback (chặn DNS rebinding), (2) trình duyệt không cho trang web khác đọc nội dung phản hồi này.
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r) {
			http.Error(w, "chỉ truy cập qua 127.0.0.1 hoặc localhost", http.StatusForbidden)
			return
		}
		w.Header().Set("content-type", "text/html; charset=utf-8")
		w.Header().Set("cache-control", "no-store")
		w.Write(bytes.Replace(uiHTML, []byte("__BROWSERD_TOKEN__"), []byte(token), 1))
	})

	api := http.NewServeMux()
	api.HandleFunc("GET /v1/profiles", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		out := []Status{}
		for _, p := range m.profiles {
			out = append(out, p.status())
		}
		m.mu.Unlock()
		reply(w, 200, out)
	})
	api.HandleFunc("PUT /v1/profiles/{name}", func(w http.ResponseWriter, r *http.Request) {
		var c Config
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&c); err != nil || c.StartURL == "" {
			fail(w, 400, "cần JSON có start_url")
			return
		}
		if err := m.put(r.PathValue("name"), c); err != nil {
			fail(w, 400, err.Error())
			return
		}
		reply(w, 200, m.get(r.PathValue("name")).status())
	})
	api.HandleFunc("DELETE /v1/profiles/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := m.remove(r.PathValue("name")); err != nil {
			fail(w, 404, err.Error())
			return
		}
		reply(w, 200, map[string]bool{"ok": true})
	})

	// mọi lệnh theo profile: tra profile trước, rồi chạy
	with := func(h func(http.ResponseWriter, *http.Request, *Profile)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			p := m.get(r.PathValue("name"))
			if p == nil {
				fail(w, 404, "không có profile "+r.PathValue("name"))
				return
			}
			h(w, r, p)
		}
	}
	api.HandleFunc("GET /v1/profiles/{name}/status", with(func(w http.ResponseWriter, r *http.Request, p *Profile) {
		reply(w, 200, p.status())
	}))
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
	api.HandleFunc("POST /v1/profiles/{name}/goto", with(func(w http.ResponseWriter, r *http.Request, p *Profile) {
		var in struct {
			URL string `json:"url"`
		}
		if !decode(w, r, &in) || in.URL == "" {
			return
		}
		p.run(w, func() (any, error) { return p.gotoURL(in.URL) })
	}))
	api.HandleFunc("POST /v1/profiles/{name}/eval", with(func(w http.ResponseWriter, r *http.Request, p *Profile) {
		var in struct {
			Expr string `json:"expr"`
		}
		if !decode(w, r, &in) || in.Expr == "" {
			return
		}
		p.run(w, func() (any, error) { return p.eval(in.Expr) })
	}))
	api.HandleFunc("POST /v1/profiles/{name}/fetch", with(func(w http.ResponseWriter, r *http.Request, p *Profile) {
		var in FetchReq
		if !decode(w, r, &in) || in.URL == "" {
			return
		}
		p.run(w, func() (any, error) { return p.fetch(in) })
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

	mux.Handle("/v1/", auth(token, api))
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

func auth(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r) {
			fail(w, 403, "chỉ truy cập qua 127.0.0.1 hoặc localhost")
			return
		}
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
