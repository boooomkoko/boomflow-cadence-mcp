package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/boooomkoko/boomflow-cadence-mcp/internal/updater"
)

const (
	ServerName       = "boomflow-cadence-mcp"
	ServerVersion    = "0.3.1"
	DefaultMCPProto  = "2025-03-26"
	FallbackMCPProto = "2024-11-05"
)

// Options configures the MCP server behavior.
type Options struct {
	ReadOnly           bool
	DisableUpdateCheck bool
	In                 io.Reader
	Out                io.Writer
	ErrOut             io.Writer
}

type Server struct {
	opts      Options
	tools     []ToolDef
	resources []ResourceDef
	prompts   []PromptDef
}

func NewServer(opts Options) *Server {
	s := &Server{opts: opts}
	s.tools = s.buildTools()
	s.resources = s.buildResources()
	s.prompts = s.buildPrompts()
	if !opts.DisableUpdateCheck {
		updater.RefreshCacheAsync("")
	}
	return s
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ServeStdio reads newline-delimited JSON-RPC 2.0 messages from In and writes responses to Out.
func (s *Server) ServeStdio(ctx context.Context) error {
	reader := bufio.NewReaderSize(s.opts.In, 128*1024)
	enc := json.NewEncoder(s.opts.Out)
	enc.SetEscapeHTML(false)

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line, err := reader.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		trimmed := strings.TrimSpace(string(line))
		if trimmed != "" {
			if resp := s.handleMessage(ctx, []byte(trimmed)); resp != nil {
				if wErr := enc.Encode(resp); wErr != nil {
					return wErr
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
	}
}

func (s *Server) handleMessage(ctx context.Context, raw []byte) *rpcResponse {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: -32700, Message: "Parse error: " + err.Error()},
		}
	}
	// JSON-RPC notifications have no ID and expect no reply.
	if len(req.ID) == 0 || string(req.ID) == "null" {
		return nil
	}

	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		negotiated := DefaultMCPProto
		if p.ProtocolVersion == FallbackMCPProto || p.ProtocolVersion == "2025-03-26" || p.ProtocolVersion == "2025-06-18" {
			negotiated = p.ProtocolVersion
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": negotiated,
				"capabilities": map[string]any{
					"tools":     map[string]any{"listChanged": false},
					"resources": map[string]any{"subscribe": false, "listChanged": false},
					"prompts":   map[string]any{"listChanged": false},
				},
				"serverInfo": map[string]any{
					"name":    ServerName,
					"version": ServerVersion,
				},
				"instructions": "Universal MCP bridge for Cadence OrCAD Capture (SPB 16.6-24.1+, Tcl/DBO) and Allegro PCB Editor (SPB 16.6-24.1+, SKILL). Always call cadence_list_instances first, inspect before editing, back up .DSN/.brd files before modifying, and use capture_save_design / allegro_save_board to verify clean saves. Read cadence://docs/capture-dbo-guide or cadence://docs/allegro-skill-guide before writing non-trivial scripts. Prefer built-in high-precision tools (capture_inspect[properties/offpage_audit/bom], capture_locate, capture_batch_edit, allegro_inspect[stackup/dfm/paths/shortcuts], allegro_locate, allegro_board_ops) before writing raw Tcl/SKILL. CRITICAL for OrCAD Capture: never pass \"NULL\" handles into DBO constructors (uncatchable C++ crash), never restore part color to 0 (COLOR0 is Pink; use 48 = DboValue_DEFAULT_OBJECT_COLOR), and use GetIsMetric-aware coordinates for UI placement. CRITICAL for Allegro: pass ?noLogview t ?silent t to axlRunBatchDBProgram, guard ads_sdart in pcbenv/env for batch exports, and check axlDBGetDesignUnits(). If cadence_list_instances reports updateAvailable or a bridge drift warning, mention it briefly so the user can run 'boomflow-cadence-mcp update'.",
			},
		}

	case "ping":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}

	case "tools/list":
		out := make([]map[string]any, 0, len(s.tools))
		for _, t := range s.tools {
			out = append(out, map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"inputSchema": t.InputSchema,
			})
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": out},
		}

	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return &rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "Invalid params: " + err.Error()},
			}
		}
		res := s.callTool(ctx, p.Name, p.Arguments)
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  res,
		}

	case "resources/list":
		out := make([]map[string]any, 0, len(s.resources))
		for _, r := range s.resources {
			out = append(out, map[string]any{
				"uri":         r.URI,
				"name":        r.Name,
				"description": r.Description,
				"mimeType":    r.MimeType,
			})
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"resources": out},
		}

	case "resources/read":
		var p struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return &rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "Invalid params: " + err.Error()},
			}
		}
		for _, r := range s.resources {
			if r.URI == p.URI {
				return &rpcResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: map[string]any{
						"contents": []map[string]any{
							{
								"uri":      r.URI,
								"mimeType": r.MimeType,
								"text":     r.Text,
							},
						},
					},
				}
			}
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32002, Message: fmt.Sprintf("Resource not found: %s", p.URI)},
		}

	case "prompts/list":
		out := make([]map[string]any, 0, len(s.prompts))
		for _, pr := range s.prompts {
			out = append(out, map[string]any{
				"name":        pr.Name,
				"description": pr.Description,
				"arguments":   pr.Arguments,
			})
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"prompts": out},
		}

	case "prompts/get":
		var p struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return &rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "Invalid params: " + err.Error()},
			}
		}
		for _, pr := range s.prompts {
			if pr.Name == p.Name {
				return &rpcResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: map[string]any{
						"description": pr.Description,
						"messages": []map[string]any{
							{
								"role": "user",
								"content": map[string]any{
									"type": "text",
									"text": pr.Render(p.Arguments),
								},
							},
						},
					},
				}
			}
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32602, Message: fmt.Sprintf("Prompt not found: %s", p.Name)},
		}

	default:
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "Method not found: " + req.Method},
		}
	}
}
