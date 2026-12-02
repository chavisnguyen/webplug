// Package mcp is the MCP server shared by all connectors: it takes a list of tools and speaks the protocol.
// A connector only supplies tools; it never writes a server.
//
// Minimal MCP over HTTP: one-way JSON-RPC, plain JSON replies (no SSE), with an Mcp-Session-Id header.
// Enough for Claude Code and for the old sync-slack-mm.go client.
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

// Serve answers one MCP request using the given tools.
func Serve(w http.ResponseWriter, r *http.Request, tools []plug.Tool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "only POST is supported", http.StatusMethodNotAllowed)
		return
	}
	// application/json is mandatory: a foreign web page cannot send that content type cross-origin without a CORS preflight (which is blocked).
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "Content-Type: application/json required", http.StatusUnsupportedMediaType)
		return
	}
	var req request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		fail(w, nil, -32700, "invalid JSON")
		return
	}
	if len(req.ID) == 0 { // notification, e.g. notifications/initialized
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
		fail(w, req.ID, -32601, "unsupported method "+req.Method)
	}
}

func call(w http.ResponseWriter, req request, tools []plug.Tool) {
	var p struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		fail(w, req.ID, -32602, "invalid params")
		return
	}
	for _, t := range tools {
		if t.Name != p.Name {
			continue
		}
		text, err := t.Handler(p.Arguments)
		if err != nil { // a tool's own error goes in the result, not as a protocol error
			text = err.Error()
		}
		ok(w, req.ID, map[string]any{
			"isError": err != nil,
			"content": []map[string]string{{"type": "text", "text": text}},
		})
		return
	}
	fail(w, req.ID, -32602, "no such tool "+p.Name)
}

func ok(w http.ResponseWriter, id json.RawMessage, result any) {
	w.Header().Set("content-type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func fail(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	w.Header().Set("content-type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg}})
}
