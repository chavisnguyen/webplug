// Package mcp is the MCP server shared by all connectors: it takes a list of tools and speaks the protocol.
// A connector only supplies tools; it never writes a server.
//
// Minimal MCP over HTTP: one-way JSON-RPC, plain JSON replies (no SSE), with an Mcp-Session-Id header.
// Supports direct per-account tool lists (/mcp/<account>) and a Composio-style Tool Router (/mcp).
package mcp

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/chavisnguyen/webplug/plug"
)

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type wireTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations"`
}

// RouterAccount describes one connected account exposed through the unified MCP Tool Router.
type RouterAccount struct {
	Name      string
	Connector string
	Session   string
	Mode      string
	Tripped   string
	Tools     []plug.Tool
}

// ServeRouter serves the unified MCP Tool Router (list_accounts, search_tools, execute_tool).
func ServeRouter(w http.ResponseWriter, r *http.Request, accounts []RouterAccount) {
	Serve(w, r, RouterTools(accounts))
}

// RouterTools builds the three meta-tools exposed by the unified /mcp router.
func RouterTools(accounts []RouterAccount) []plug.Tool {
	obj := func(props map[string]any, req ...string) map[string]any {
		m := map[string]any{"type": "object", "properties": props}
		if len(req) > 0 {
			m["required"] = req
		}
		return m
	}
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }

	return []plug.Tool{
		{
			Name:        "list_accounts",
			Description: "List connected accounts, their connector, login status, and read_only/read_write mode.",
			ReadOnly:    true,
			InputSchema: obj(map[string]any{
				"connector": str("optional connector ID filter, e.g. slack"),
			}),
			Handler: func(args map[string]any) (string, error) {
				connFilter := strings.ToLower(strings.TrimSpace(strArg(args, "connector")))
				type item struct {
					Name       string `json:"name"`
					Connector  string `json:"connector"`
					Session    string `json:"session"`
					Mode       string `json:"mode"`
					Tripped    string `json:"tripped,omitempty"`
					ToolsCount int    `json:"tools_count"`
				}
				out := make([]item, 0, len(accounts))
				for _, a := range accounts {
					if connFilter != "" && strings.ToLower(a.Connector) != connFilter {
						continue
					}
					out = append(out, item{
						Name:       a.Name,
						Connector:  a.Connector,
						Session:    a.Session,
						Mode:       a.Mode,
						Tripped:    a.Tripped,
						ToolsCount: len(a.Tools),
					})
				}
				b, _ := json.MarshalIndent(out, "", "  ")
				return string(b), nil
			},
		},
		{
			Name:        "search_tools",
			Description: "Discover available tools across connected accounts, including descriptions, read_only status, and inputSchema.",
			ReadOnly:    true,
			InputSchema: obj(map[string]any{
				"query":     str("optional keyword to match against tool name, description, connector, or account"),
				"connector": str("optional connector ID filter, e.g. slack"),
				"account":   str("optional account name filter, e.g. slack-mm"),
				"read_only": map[string]any{"type": "boolean", "description": "if true, return only read-only tools"},
			}),
			Handler: func(args map[string]any) (string, error) {
				q := strings.ToLower(strings.TrimSpace(strArg(args, "query")))
				connFilter := strings.ToLower(strings.TrimSpace(strArg(args, "connector")))
				accFilter := strings.ToLower(strings.TrimSpace(strArg(args, "account")))
				onlyRead, _ := args["read_only"].(bool)

				type match struct {
					Account     string         `json:"account"`
					Connector   string         `json:"connector"`
					Tool        string         `json:"tool"`
					Description string         `json:"description"`
					ReadOnly    bool           `json:"read_only"`
					Allowed     bool           `json:"allowed"`
					InputSchema map[string]any `json:"inputSchema"`
				}
				out := []match{}
				for _, a := range accounts {
					if connFilter != "" && strings.ToLower(a.Connector) != connFilter {
						continue
					}
					if accFilter != "" && strings.ToLower(a.Name) != accFilter {
						continue
					}
					for _, t := range a.Tools {
						if onlyRead && !t.ReadOnly {
							continue
						}
						if q != "" {
							hay := strings.ToLower(a.Name + " " + a.Connector + " " + t.Name + " " + t.Description)
							if !strings.Contains(hay, q) {
								continue
							}
						}
						schema := t.InputSchema
						if schema == nil {
							schema = map[string]any{"type": "object"}
						}
						out = append(out, match{
							Account:     a.Name,
							Connector:   a.Connector,
							Tool:        t.Name,
							Description: t.Description,
							ReadOnly:    t.ReadOnly,
							Allowed:     t.ReadOnly || a.Mode == "read_write",
							InputSchema: schema,
						})
					}
				}
				b, _ := json.MarshalIndent(out, "", "  ")
				return string(b), nil
			},
		},
		{
			Name:        "execute_tool",
			Description: "Execute a tool on a specific connected account. Discover account names, tool names, and schemas via list_accounts and search_tools first.",
			ReadOnly:    false,
			InputSchema: obj(map[string]any{
				"account":   str("account name, e.g. slack-mm"),
				"tool":      str("tool name, e.g. conversations_history"),
				"arguments": map[string]any{"type": "object", "description": "arguments object matching the tool's inputSchema"},
			}, "account", "tool"),
			Handler: func(args map[string]any) (string, error) {
				accName := strings.TrimSpace(strArg(args, "account"))
				toolName := strings.TrimSpace(strArg(args, "tool"))
				if accName == "" || toolName == "" {
					return "", fmt.Errorf("account and tool are required")
				}
				toolArgs, _ := args["arguments"].(map[string]any)
				if toolArgs == nil {
					toolArgs = map[string]any{}
				}
				for _, a := range accounts {
					if a.Name != accName {
						continue
					}
					for _, t := range a.Tools {
						if t.Name == toolName {
							start := time.Now()
							out, err := t.Handler(toolArgs)
							logAudit(accName, toolName, t.ReadOnly, time.Since(start), err)
							return out, err
						}
					}
					err := fmt.Errorf("no such tool %q on account %q", toolName, accName)
					logAudit(accName, toolName, false, 0, err)
					return "", err
				}
				err := fmt.Errorf("no such account %q", accName)
				logAudit(accName, toolName, false, 0, err)
				return "", err
			},
		},
	}
}

func strArg(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return s
}

func toWireTools(tools []plug.Tool) []wireTool {
	out := make([]wireTool, 0, len(tools))
	for _, t := range tools {
		schema := t.InputSchema
		if schema == nil {
			schema = map[string]any{"type": "object"}
		}
		out = append(out, wireTool{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: schema,
			Annotations: map[string]any{
				"readOnlyHint":    t.ReadOnly,
				"destructiveHint": !t.ReadOnly,
			},
		})
	}
	return out
}

func isNotification(id json.RawMessage) bool {
	trimmed := bytes.TrimSpace(id)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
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
	if isNotification(req.ID) { // notification, e.g. notifications/initialized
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
		ok(w, req.ID, map[string]any{"tools": toWireTools(tools)})
	case "tools/call":
		call(w, req, tools)
	default:
		fail(w, req.ID, -32601, "unsupported method "+req.Method)
	}
}

func logAudit(account, tool string, readOnly bool, dur time.Duration, err error) {
	mode := "write"
	if readOnly {
		mode = "read"
	}
	if err != nil {
		log.Printf("[audit] mcp account=%s tool=%s access=%s ok=false dur=%s err=%q", account, tool, mode, dur.Round(time.Millisecond), err.Error())
		return
	}
	log.Printf("[audit] mcp account=%s tool=%s access=%s ok=true dur=%s", account, tool, mode, dur.Round(time.Millisecond))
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
		start := time.Now()
		text, err := t.Handler(p.Arguments)
		if t.Name != "execute_tool" && t.Name != "list_accounts" && t.Name != "search_tools" {
			logAudit("-", t.Name, t.ReadOnly, time.Since(start), err)
		}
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
