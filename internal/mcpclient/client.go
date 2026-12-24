// Package mcpclient manages connections to external JSON-RPC 2.0 MCP stdio servers.
package mcpclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/shell"
)

// ToolDef describes a tool exposed by an external MCP server.
type ToolDef struct {
	Server      string          `json:"server"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      *int64 `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolsListResult struct {
	Tools []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"inputSchema"`
	} `json:"tools"`
}

type toolsCallResult struct {
	Content []struct {
		Type     string `json:"type"`
		Text     string `json:"text,omitempty"`
		MimeType string `json:"mimeType,omitempty"`
	} `json:"content"`
	IsError bool `json:"isError,omitempty"`
}

// Manager spawns and communicates with enabled external MCP stdio servers.
type Manager struct {
	mu      sync.RWMutex
	clients map[string]*serverConn
	closed  bool
}

// NewManager creates an empty MCP client Manager.
func NewManager() *Manager {
	return &Manager{
		clients: make(map[string]*serverConn),
	}
}

// Start spawns all enabled MCP servers in cfg and performs initialize + tools/list handshakes.
// If any enabled server fails to start or handshake, already-started servers are closed.
func (m *Manager) Start(ctx context.Context, servers []config.MCPServerConfig) error {
	for _, srv := range servers {
		if !srv.Enabled {
			continue
		}
		if err := m.startServer(ctx, srv); err != nil {
			_ = m.Close()
			return err
		}
	}
	return nil
}

func (m *Manager) startServer(ctx context.Context, srv config.MCPServerConfig) error {
	name := strings.TrimSpace(srv.Name)
	if name == "" {
		return fmt.Errorf("mcp server name cannot be empty")
	}
	if strings.TrimSpace(srv.Command) == "" {
		return fmt.Errorf("mcp server %q: command is required for stdio transport", name)
	}

	procCtx, procCancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, srv.Command, srv.Args...) // #nosec G204 -- configured external MCP server command
	if len(srv.Env) > 0 {
		cmd.Env = mergeEnv(os.Environ(), srv.Env)
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		procCancel()
		return fmt.Errorf("mcp server %q stdin pipe: %w", name, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		procCancel()
		_ = stdin.Close()
		return fmt.Errorf("mcp server %q stdout pipe: %w", name, err)
	}
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		procCancel()
		return fmt.Errorf("start mcp server %q: %w", name, err)
	}

	var waitOnce sync.Once
	var waitErr error
	waitFn := func() error {
		waitOnce.Do(func() {
			err := cmd.Wait()
			if err != nil && procCtx.Err() == nil {
				waitErr = err
			}
		})
		return waitErr
	}

	return m.connectStdio(ctx, name, stdout, stdin, procCancel, waitFn, stdout)
}

// ConnectStdio attaches an already-open stdio stream (such as io.Pipe) under serverName,
// runs the MCP initialize + tools/list handshake, and registers its tools.
func (m *Manager) ConnectStdio(ctx context.Context, serverName string, r io.Reader, w io.WriteCloser, closers ...io.Closer) error {
	return m.connectStdio(ctx, serverName, r, w, nil, nil, closers...)
}

func (m *Manager) connectStdio(
	ctx context.Context,
	serverName string,
	r io.Reader,
	w io.WriteCloser,
	cancel context.CancelFunc,
	waitFn func() error,
	closers ...io.Closer,
) error {
	name := strings.TrimSpace(serverName)
	if name == "" {
		if cancel != nil {
			cancel()
		}
		return fmt.Errorf("mcp server name cannot be empty")
	}
	if r == nil || w == nil {
		if cancel != nil {
			cancel()
		}
		return fmt.Errorf("mcp server %q requires non-nil reader and writer", name)
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return fmt.Errorf("mcp manager is closed")
	}
	if _, exists := m.clients[name]; exists {
		m.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return fmt.Errorf("mcp server %q already connected", name)
	}
	m.mu.Unlock()

	conn := newServerConn(name, r, w, cancel, waitFn, closers)
	if err := conn.handshake(ctx); err != nil {
		_ = conn.Close()
		return fmt.Errorf("mcp server %q handshake: %w", name, err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		_ = conn.Close()
		return fmt.Errorf("mcp manager is closed")
	}
	m.clients[name] = conn
	return nil
}

// ListTools returns all tools discovered across connected MCP servers.
func (m *Manager) ListTools(_ context.Context) []ToolDef {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var all []ToolDef
	for _, conn := range m.clients {
		all = append(all, conn.tools...)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Server != all[j].Server {
			return all[i].Server < all[j].Server
		}
		return all[i].Name < all[j].Name
	})
	return all
}

// CallTool invokes toolName on serverName with JSON-encoded argsJSON and returns the text result.
func (m *Manager) CallTool(ctx context.Context, serverName, toolName, argsJSON string) (string, error) {
	if strings.TrimSpace(toolName) == "" {
		return "", fmt.Errorf("tool name cannot be empty")
	}

	m.mu.RLock()
	conn, ok := m.clients[serverName]
	m.mu.RUnlock()
	if !ok {
		return "", fmt.Errorf("mcp server %q not connected", serverName)
	}

	argsRaw, err := normalizeArgsJSON(argsJSON)
	if err != nil {
		return "", fmt.Errorf("invalid tool arguments json: %w", err)
	}

	rawResult, err := conn.call(ctx, constants.MCPMethodToolsCall, map[string]any{
		"name":      toolName,
		"arguments": argsRaw,
	})
	if err != nil {
		return "", err
	}

	var res toolsCallResult
	if err := json.Unmarshal(rawResult, &res); err != nil {
		return "", fmt.Errorf("decode tools/call result: %w", err)
	}

	text := formatContentBlocks(res)
	if res.IsError {
		return text, fmt.Errorf("mcp tool %s/%s failed: %s", serverName, toolName, text)
	}
	return text, nil
}

// Close terminates all connected MCP server streams and processes.
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	conns := make([]*serverConn, 0, len(m.clients))
	for _, conn := range m.clients {
		conns = append(conns, conn)
	}
	m.clients = make(map[string]*serverConn)
	m.mu.Unlock()

	var errs []error
	for _, conn := range conns {
		if err := conn.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

type serverConn struct {
	name    string
	r       io.Reader
	w       io.WriteCloser
	cancel  context.CancelFunc
	waitFn  func() error
	closers []io.Closer

	nextID    atomic.Int64
	writeMu   sync.Mutex
	pendingMu sync.Mutex
	pending   map[int64]chan rpcResponse
	tools     []ToolDef
	done      chan struct{}
	closeOnce sync.Once
}

func newServerConn(
	name string,
	r io.Reader,
	w io.WriteCloser,
	cancel context.CancelFunc,
	waitFn func() error,
	closers []io.Closer,
) *serverConn {
	c := &serverConn{
		name:    name,
		r:       r,
		w:       w,
		cancel:  cancel,
		waitFn:  waitFn,
		closers: closers,
		pending: make(map[int64]chan rpcResponse),
		done:    make(chan struct{}),
	}
	go c.readLoop()
	return c
}

func (c *serverConn) handshake(ctx context.Context) error {
	_, err := c.call(ctx, constants.MCPMethodInitialize, map[string]any{
		"protocolVersion": constants.MCPProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    constants.AppName,
			"version": constants.MCPServerVersion,
		},
	})
	if err != nil {
		return fmt.Errorf("initialize: %w", err)
	}

	if err := c.notify(constants.MCPMethodInitialized, map[string]any{}); err != nil {
		return fmt.Errorf("notifications/initialized: %w", err)
	}

	rawTools, err := c.call(ctx, constants.MCPMethodToolsList, map[string]any{})
	if err != nil {
		return fmt.Errorf("tools/list: %w", err)
	}

	var list toolsListResult
	if err := json.Unmarshal(rawTools, &list); err != nil {
		return fmt.Errorf("decode tools/list: %w", err)
	}

	c.tools = make([]ToolDef, 0, len(list.Tools))
	for _, t := range list.Tools {
		c.tools = append(c.tools, ToolDef{
			Server:      c.name,
			Name:        t.Name,
			Description: t.Description,
			InputSchema: t.InputSchema,
		})
	}
	return nil
}

func (c *serverConn) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	ch := make(chan rpcResponse, 1)

	c.pendingMu.Lock()
	select {
	case <-c.done:
		c.pendingMu.Unlock()
		return nil, fmt.Errorf("mcp connection %q closed", c.name)
	default:
		c.pending[id] = ch
	}
	c.pendingMu.Unlock()

	cleanupPending := func() {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
	}

	req := rpcRequest{
		JSONRPC: constants.JSONRPCVersion,
		ID:      &id,
		Method:  method,
		Params:  params,
	}
	if err := c.writeJSON(req); err != nil {
		cleanupPending()
		return nil, err
	}

	select {
	case <-ctx.Done():
		cleanupPending()
		return nil, ctx.Err()
	case <-c.done:
		cleanupPending()
		return nil, fmt.Errorf("mcp connection %q closed while waiting for %s", c.name, method)
	case resp, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("mcp connection %q closed while waiting for %s", c.name, method)
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("rpc error %d: %s", resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	}
}

func (c *serverConn) notify(method string, params any) error {
	return c.writeJSON(rpcRequest{
		JSONRPC: constants.JSONRPCVersion,
		Method:  method,
		Params:  params,
	})
}

func (c *serverConn) writeJSON(v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("marshal rpc request: %w", err)
	}
	payload = append(payload, '\n')

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := c.w.Write(payload); err != nil {
		return fmt.Errorf("write rpc request: %w", err)
	}
	return nil
}

func (c *serverConn) readLoop() {
	defer close(c.done)
	defer c.failAllPending()

	scanner := bufio.NewScanner(c.r)
	scanner.Buffer(make([]byte, 64*1024), constants.DefaultMCPMaxLineBytes)
	for scanner.Scan() {
		trimmed := bytes.TrimSpace(scanner.Bytes())
		if len(trimmed) == 0 {
			continue
		}
		var resp rpcResponse
		if err := json.Unmarshal(trimmed, &resp); err != nil {
			continue
		}
		var id int64
		if err := json.Unmarshal(resp.ID, &id); err != nil {
			continue
		}
		c.pendingMu.Lock()
		ch, ok := c.pending[id]
		if ok {
			delete(c.pending, id)
		}
		c.pendingMu.Unlock()
		if ok {
			ch <- resp
		}
	}
}

func (c *serverConn) failAllPending() {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
}

func (c *serverConn) Close() error {
	var closeErr error
	c.closeOnce.Do(func() {
		if c.cancel != nil {
			c.cancel()
		}
		var errs []error
		if c.w != nil {
			if err := c.w.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		for i := len(c.closers) - 1; i >= 0; i-- {
			if c.closers[i] == nil {
				continue
			}
			if err := c.closers[i].Close(); err != nil {
				errs = append(errs, err)
			}
		}
		<-c.done
		if c.waitFn != nil {
			if err := c.waitFn(); err != nil {
				errs = append(errs, err)
			}
		}
		closeErr = errors.Join(errs...)
	})
	return closeErr
}

func normalizeArgsJSON(raw string) (json.RawMessage, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return json.RawMessage("{}"), nil
	}
	if !json.Valid([]byte(trimmed)) {
		return nil, fmt.Errorf("malformed json")
	}
	return json.RawMessage(trimmed), nil
}

func formatContentBlocks(res toolsCallResult) string {
	parts := make([]string, 0, len(res.Content))
	for _, block := range res.Content {
		switch block.Type {
		case "text":
			if block.Text != "" {
				parts = append(parts, block.Text)
			}
		case "image":
			parts = append(parts, fmt.Sprintf("[image: %s]", block.MimeType))
		default:
			if block.Text != "" {
				parts = append(parts, block.Text)
			}
		}
	}
	return shell.MaskSecrets(strings.Join(parts, "\n"))
}

func mergeEnv(base []string, extra map[string]string) []string {
	envMap := make(map[string]string, len(base)+len(extra))
	for _, entry := range base {
		k, v, ok := strings.Cut(entry, "=")
		if ok {
			envMap[k] = v
		}
	}
	for k, v := range extra {
		envMap[k] = v
	}
	merged := make([]string, 0, len(envMap))
	for k, v := range envMap {
		merged = append(merged, k+"="+v)
	}
	sort.Strings(merged)
	return merged
}
