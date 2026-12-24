// Package mcpserver exposes core desktop capabilities as a JSON-RPC 2.0 MCP stdio server.
package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/IlucielI/computer-voice-agent/internal/browser"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/input"
	"github.com/IlucielI/computer-voice-agent/internal/memory"
	"github.com/IlucielI/computer-voice-agent/internal/screen"
	"github.com/IlucielI/computer-voice-agent/internal/shell"
)

// Deps bundles the backing interfaces exposed by the MCP server.
type Deps struct {
	Shell             shell.Executor
	Screen            screen.Capturer
	Accessibility     screen.AccessibilityReader
	Input             input.Controller
	Browser           browser.Driver
	Memory            memory.Store
	MemoryTopK        int
	MemoryMaxDistance float64
}

// Server serves JSON-RPC 2.0 MCP requests over a line-delimited stdio stream.
type Server struct {
	deps    Deps
	writeMu sync.Mutex
}

// NewServer constructs an MCP Server backed by the provided desktop interfaces.
func NewServer(deps Deps) *Server {
	return &Server{deps: deps}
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

type toolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type contentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

type toolsCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type toolsCallResult struct {
	Content []contentBlock `json:"content"`
	IsError bool           `json:"isError,omitempty"`
}

type readLine struct {
	line []byte
	err  error
}

// Serve processes newline-delimited JSON-RPC 2.0 MCP requests from r and writes responses to w
// until r reaches EOF or ctx is canceled.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	if r == nil || w == nil {
		return fmt.Errorf("mcp server requires non-nil reader and writer")
	}

	lines := make(chan readLine, 1)
	go scanLines(r, lines)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case item, ok := <-lines:
			if !ok {
				return nil
			}
			if item.err != nil {
				return item.err
			}
			if err := s.handleLine(ctx, item.line, w); err != nil {
				return err
			}
		}
	}
}

func scanLines(r io.Reader, out chan<- readLine) {
	defer close(out)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), constants.DefaultMCPMaxLineBytes)
	for scanner.Scan() {
		line := append([]byte(nil), scanner.Bytes()...)
		out <- readLine{line: line}
	}
	if err := scanner.Err(); err != nil {
		out <- readLine{err: err}
	}
}

func (s *Server) handleLine(ctx context.Context, raw []byte, w io.Writer) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}

	var req rpcRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		return s.writeResponse(w, rpcResponse{
			JSONRPC: constants.JSONRPCVersion,
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: constants.JSONRPCParseError, Message: fmt.Sprintf("invalid json: %v", err)},
		})
	}

	if req.JSONRPC != constants.JSONRPCVersion || strings.TrimSpace(req.Method) == "" {
		if isNotification(req.ID) {
			return nil
		}
		return s.writeResponse(w, rpcResponse{
			JSONRPC: constants.JSONRPCVersion,
			ID:      req.ID,
			Error:   &rpcError{Code: constants.JSONRPCInvalidRequest, Message: "invalid JSON-RPC 2.0 request"},
		})
	}

	if isNotification(req.ID) {
		return nil
	}

	resp := s.dispatch(ctx, req)
	return s.writeResponse(w, resp)
}

func isNotification(id json.RawMessage) bool {
	trimmed := bytes.TrimSpace(id)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

func (s *Server) dispatch(ctx context.Context, req rpcRequest) rpcResponse {
	switch req.Method {
	case constants.MCPMethodInitialize:
		return rpcResponse{
			JSONRPC: constants.JSONRPCVersion,
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": constants.MCPProtocolVersion,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    constants.MCPServerName,
					"version": constants.MCPServerVersion,
				},
			},
		}
	case constants.MCPMethodToolsList:
		return rpcResponse{
			JSONRPC: constants.JSONRPCVersion,
			ID:      req.ID,
			Result: map[string]any{
				"tools": toolDefinitions(),
			},
		}
	case constants.MCPMethodToolsCall:
		return s.handleToolsCall(ctx, req)
	default:
		return rpcResponse{
			JSONRPC: constants.JSONRPCVersion,
			ID:      req.ID,
			Error:   &rpcError{Code: constants.JSONRPCMethodNotFound, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}
	}
}

func (s *Server) handleToolsCall(ctx context.Context, req rpcRequest) rpcResponse {
	var params toolsCallParams
	if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.Name) == "" {
		return rpcResponse{
			JSONRPC: constants.JSONRPCVersion,
			ID:      req.ID,
			Error:   &rpcError{Code: constants.JSONRPCInvalidParams, Message: "invalid tools/call params"},
		}
	}

	result := s.executeTool(ctx, params.Name, params.Arguments)
	return rpcResponse{
		JSONRPC: constants.JSONRPCVersion,
		ID:      req.ID,
		Result:  result,
	}
}

func (s *Server) executeTool(ctx context.Context, name string, rawArgs json.RawMessage) toolsCallResult {
	switch name {
	case constants.MCPToolShellRun:
		return s.callShellRun(ctx, rawArgs)
	case constants.MCPToolScreenCapture:
		return s.callScreenCapture(ctx)
	case constants.MCPToolAccessibilityElements:
		return s.callAccessibilityElements(ctx)
	case constants.MCPToolInputClick:
		return s.callInputClick(ctx, rawArgs)
	case constants.MCPToolInputType:
		return s.callInputType(ctx, rawArgs)
	case constants.MCPToolBrowserOpen:
		return s.callBrowserOpen(ctx, rawArgs)
	case constants.MCPToolMemoryRecall:
		return s.callMemoryRecall(ctx, rawArgs)
	default:
		return toolError(fmt.Sprintf("unknown tool: %s", name))
	}
}

func (s *Server) callShellRun(ctx context.Context, rawArgs json.RawMessage) toolsCallResult {
	if s.deps.Shell == nil {
		return toolError("shell executor not configured")
	}
	var args struct {
		Command string `json:"command"`
	}
	if err := decodeArgs(rawArgs, &args); err != nil || strings.TrimSpace(args.Command) == "" {
		return toolError("shell_run requires a non-empty command")
	}
	out, err := s.deps.Shell.Run(ctx, args.Command)
	masked := shell.MaskSecrets(strings.TrimSpace(out))
	if err != nil {
		if masked != "" {
			return toolError(fmt.Sprintf("%v\n%s", err, masked))
		}
		return toolError(err.Error())
	}
	return textResult(masked)
}

func (s *Server) callScreenCapture(ctx context.Context) toolsCallResult {
	if s.deps.Screen == nil {
		return toolError("screen capturer not configured")
	}
	png, err := s.deps.Screen.CapturePNG(ctx)
	if err != nil {
		return toolError(err.Error())
	}
	return toolsCallResult{
		Content: []contentBlock{
			{
				Type:     "image",
				Data:     base64.StdEncoding.EncodeToString(png),
				MimeType: "image/png",
			},
		},
	}
}

func (s *Server) callAccessibilityElements(ctx context.Context) toolsCallResult {
	if s.deps.Accessibility == nil {
		return toolError("accessibility reader not configured")
	}
	elements, err := s.deps.Accessibility.FocusedElements(ctx)
	if err != nil {
		return toolError(err.Error())
	}
	encoded, err := json.Marshal(elements)
	if err != nil {
		return toolError(fmt.Sprintf("marshal accessibility elements: %v", err))
	}
	return textResult(string(encoded))
}

func (s *Server) callInputClick(ctx context.Context, rawArgs json.RawMessage) toolsCallResult {
	if s.deps.Input == nil {
		return toolError("input controller not configured")
	}
	var args struct {
		X *int `json:"x"`
		Y *int `json:"y"`
	}
	if err := decodeArgs(rawArgs, &args); err != nil || args.X == nil || args.Y == nil {
		return toolError("input_click requires integer x and y")
	}
	if err := s.deps.Input.Click(ctx, *args.X, *args.Y); err != nil {
		return toolError(err.Error())
	}
	return textResult(fmt.Sprintf("clicked (%d,%d)", *args.X, *args.Y))
}

func (s *Server) callInputType(ctx context.Context, rawArgs json.RawMessage) toolsCallResult {
	if s.deps.Input == nil {
		return toolError("input controller not configured")
	}
	var args struct {
		Text *string `json:"text"`
	}
	if err := decodeArgs(rawArgs, &args); err != nil || args.Text == nil {
		return toolError("input_type requires text")
	}
	if err := s.deps.Input.TypeText(ctx, *args.Text); err != nil {
		return toolError(err.Error())
	}
	return textResult("typed text")
}

func (s *Server) callBrowserOpen(ctx context.Context, rawArgs json.RawMessage) toolsCallResult {
	if s.deps.Browser == nil {
		return toolError("browser driver not configured")
	}
	var args struct {
		URL string `json:"url"`
	}
	if err := decodeArgs(rawArgs, &args); err != nil || strings.TrimSpace(args.URL) == "" {
		return toolError("browser_open requires a non-empty url")
	}
	if err := s.deps.Browser.Open(ctx, args.URL); err != nil {
		return toolError(err.Error())
	}
	return textResult(fmt.Sprintf("opened %s", args.URL))
}

func (s *Server) callMemoryRecall(ctx context.Context, rawArgs json.RawMessage) toolsCallResult {
	if s.deps.Memory == nil {
		return toolError("memory store not configured")
	}
	var args struct {
		Query string `json:"query"`
		TopK  int    `json:"top_k"`
	}
	if err := decodeArgs(rawArgs, &args); err != nil || strings.TrimSpace(args.Query) == "" {
		return toolError("memory_recall requires a non-empty query")
	}

	topK := args.TopK
	if topK <= 0 {
		topK = s.deps.MemoryTopK
	}
	if topK <= 0 {
		topK = constants.DefaultMemoryTopK
	}

	maxDist := s.deps.MemoryMaxDistance
	if maxDist <= 0 {
		maxDist = constants.DefaultMemoryMaxDistance
	}

	memories, err := s.deps.Memory.Search(ctx, args.Query, topK, maxDist)
	if err != nil {
		return toolError(err.Error())
	}
	encoded, err := json.Marshal(memories)
	if err != nil {
		return toolError(fmt.Sprintf("marshal memories: %v", err))
	}
	return textResult(string(encoded))
}

func (s *Server) writeResponse(w io.Writer, resp rpcResponse) error {
	payload, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("marshal rpc response: %w", err)
	}
	payload = append(payload, '\n')

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := w.Write(payload); err != nil {
		return fmt.Errorf("write rpc response: %w", err)
	}
	return nil
}

func decodeArgs(raw json.RawMessage, target any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	return json.Unmarshal(trimmed, target)
}

func textResult(text string) toolsCallResult {
	return toolsCallResult{
		Content: []contentBlock{{Type: "text", Text: text}},
	}
}

func toolError(msg string) toolsCallResult {
	return toolsCallResult{
		Content: []contentBlock{{Type: "text", Text: msg}},
		IsError: true,
	}
}

func toolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        constants.MCPToolShellRun,
			Description: "Execute a local shell command and return stdout/stderr with secrets masked.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{"type": "string", "description": "Shell command to execute"},
				},
				"required": []string{"command"},
			},
		},
		{
			Name:        constants.MCPToolScreenCapture,
			Description: "Capture a compressed PNG screenshot of the active display.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        constants.MCPToolAccessibilityElements,
			Description: "List interactive UI elements from the active window's accessibility tree.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        constants.MCPToolInputClick,
			Description: "Click the mouse cursor at screen coordinates (x, y).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"x": map[string]any{"type": "integer", "description": "Horizontal coordinate"},
					"y": map[string]any{"type": "integer", "description": "Vertical coordinate"},
				},
				"required": []string{"x", "y"},
			},
		},
		{
			Name:        constants.MCPToolInputType,
			Description: "Type text using the OS keyboard controller.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"text": map[string]any{"type": "string", "description": "Text to type"},
				},
				"required": []string{"text"},
			},
		},
		{
			Name:        constants.MCPToolBrowserOpen,
			Description: "Open a URL in the browser via CDP.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{"type": "string", "description": "URL to navigate to"},
				},
				"required": []string{"url"},
			},
		},
		{
			Name:        constants.MCPToolMemoryRecall,
			Description: "Search local episodic vector memory for relevant past context.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{"type": "string", "description": "Semantic search query"},
					"top_k": map[string]any{"type": "integer", "description": "Maximum results to return"},
				},
				"required": []string{"query"},
			},
		},
	}
}
