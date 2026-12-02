// Package mcp là máy chủ MCP dùng chung cho mọi connector: nhận một danh sách tool rồi phục vụ giao thức.
// Connector chỉ cung cấp tool, không phải viết máy chủ.
//
// MCP tối thiểu qua HTTP: JSON-RPC một chiều, trả JSON thường (không SSE), có Mcp-Session-Id.
// Đủ cho Claude Code và cho client cũ sync-slack-mm.go.
package mcp

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/chavisnguyen/webplug/plug"
)

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// Serve trả lời một lời gọi MCP bằng bộ tool đã cho.
func Serve(w http.ResponseWriter, r *http.Request, tools []plug.Tool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "chỉ hỗ trợ POST", http.StatusMethodNotAllowed)
		return
	}
	// Bắt buộc application/json: trang web lạ không gửi được kiểu này mà không qua preflight CORS (bị chặn).
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "cần Content-Type: application/json", http.StatusUnsupportedMediaType)
		return
	}
	var req request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		fail(w, nil, -32700, "JSON không hợp lệ")
		return
	}
	if len(req.ID) == 0 { // notification, vd notifications/initialized
		w.WriteHeader(http.StatusAccepted)
		return
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(req.Params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = "2025-03-26"
		}
		sid := make([]byte, 16)
		rand.Read(sid)
		w.Header().Set("Mcp-Session-Id", hex.EncodeToString(sid))
		ok(w, req.ID, map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "webplug", "version": "0.1.0"},
		})
	case "ping":
		ok(w, req.ID, map[string]any{})
	case "tools/list":
		ok(w, req.ID, map[string]any{"tools": tools})
	case "tools/call":
		call(w, req, tools)
	default:
		fail(w, req.ID, -32601, "không hỗ trợ "+req.Method)
	}
}

func call(w http.ResponseWriter, req request, tools []plug.Tool) {
	var p struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		fail(w, req.ID, -32602, "params không hợp lệ")
		return
	}
	for _, t := range tools {
		if t.Name != p.Name {
			continue
		}
		text, err := t.Handler(p.Arguments)
		if err != nil { // lỗi của tool trả trong kết quả, không phải lỗi giao thức
			text = err.Error()
		}
		ok(w, req.ID, map[string]any{
			"isError": err != nil,
			"content": []map[string]string{{"type": "text", "text": text}},
		})
		return
	}
	fail(w, req.ID, -32602, "không có tool "+p.Name)
}

func ok(w http.ResponseWriter, id json.RawMessage, result any) {
	w.Header().Set("content-type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func fail(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	w.Header().Set("content-type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg}})
}
