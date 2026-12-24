package mcpserver_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/mcpserver"
	"github.com/IlucielI/computer-voice-agent/internal/memory"
	"github.com/IlucielI/computer-voice-agent/internal/screen"
)

type stubShell struct {
	lastCmd string
	out     string
	err     error
}

func (s *stubShell) Run(_ context.Context, command string) (string, error) {
	s.lastCmd = command
	return s.out, s.err
}

type stubScreen struct {
	png []byte
}

func (s *stubScreen) CapturePNG(_ context.Context) ([]byte, error) {
	return s.png, nil
}

func (s *stubScreen) HasChanged(_, _ []byte) bool { return false }

type stubAccessibility struct {
	elements []screen.Element
}

func (s *stubAccessibility) FocusedElements(_ context.Context) ([]screen.Element, error) {
	return s.elements, nil
}

type stubInput struct {
	clickedX, clickedY int
	typedText          string
}

func (s *stubInput) Click(_ context.Context, x, y int) error {
	s.clickedX = x
	s.clickedY = y
	return nil
}

func (s *stubInput) TypeText(_ context.Context, text string) error {
	s.typedText = text
	return nil
}

func (s *stubInput) Hotkey(_ context.Context, _ ...string) error { return nil }
func (s *stubInput) Scroll(_ context.Context, _, _ int) error    { return nil }

type stubBrowser struct {
	openedURL string
}

func (s *stubBrowser) Open(_ context.Context, url string) error {
	s.openedURL = url
	return nil
}
func (s *stubBrowser) Click(_ context.Context, _ string) error   { return nil }
func (s *stubBrowser) Type(_ context.Context, _, _ string) error { return nil }

type stubMemory struct {
	lastQuery string
	lastTopK  int
	results   []memory.EpisodicMemory
}

func (s *stubMemory) SaveEpisodic(_ context.Context, _ string, _ []string) error { return nil }
func (s *stubMemory) Search(_ context.Context, query string, topK int, _ float64) ([]memory.EpisodicMemory, error) {
	s.lastQuery = query
	s.lastTopK = topK
	return s.results, nil
}
func (s *stubMemory) Clear(_ context.Context) error { return nil }
func (s *stubMemory) Close() error                  { return nil }

type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func TestServer_ServeEndToEndOverPipe(t *testing.T) {
	sh := &stubShell{out: "ok API_KEY=supersecret123"}
	sc := &stubScreen{png: []byte("fake-png")}
	ax := &stubAccessibility{elements: []screen.Element{{Role: "button", Name: "Submit", X: 10, Y: 20}}}
	in := &stubInput{}
	br := &stubBrowser{}
	mem := &stubMemory{
		results: []memory.EpisodicMemory{
			{ID: 1, Summary: "Deployed staging service", Tags: []string{"ops"}, Distance: 0.12},
		},
	}

	srv := mcpserver.NewServer(mcpserver.Deps{
		Shell:         sh,
		Screen:        sc,
		Accessibility: ax,
		Input:         in,
		Browser:       br,
		Memory:        mem,
	})

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- srv.Serve(ctx, inR, outW)
	}()

	scanner := bufio.NewScanner(outR)
	sendAndRead := func(req string) rpcResp {
		t.Helper()
		if _, err := io.WriteString(inW, req+"\n"); err != nil {
			t.Fatalf("write request: %v", err)
		}
		if !scanner.Scan() {
			t.Fatalf("expected response line, scan err=%v", scanner.Err())
		}
		var resp rpcResp
		if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal response %q: %v", scanner.Text(), err)
		}
		return resp
	}

	// 1. initialize
	initResp := sendAndRead(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}
	if !strings.Contains(string(initResp.Result), constants.MCPProtocolVersion) {
		t.Fatalf("expected protocolVersion %s in %s", constants.MCPProtocolVersion, initResp.Result)
	}

	// 2. notifications/initialized (must not produce a response)
	if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`+"\n"); err != nil {
		t.Fatalf("write notification: %v", err)
	}

	// 3. tools/list
	listResp := sendAndRead(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	if listResp.Error != nil {
		t.Fatalf("tools/list error: %+v", listResp.Error)
	}
	var listData struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(listResp.Result, &listData); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(listData.Tools) != 7 {
		t.Fatalf("expected 7 tools, got %d", len(listData.Tools))
	}

	// 4. tools/call shell_run
	shellResp := sendAndRead(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"shell_run","arguments":{"command":"echo hi"}}}`)
	if shellResp.Error != nil {
		t.Fatalf("shell_run rpc error: %+v", shellResp.Error)
	}
	if sh.lastCmd != "echo hi" {
		t.Fatalf("expected command 'echo hi', got %q", sh.lastCmd)
	}
	if strings.Contains(string(shellResp.Result), "supersecret123") {
		t.Fatalf("expected secret to be masked in %s", shellResp.Result)
	}
	if !strings.Contains(string(shellResp.Result), "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in %s", shellResp.Result)
	}

	// 5. tools/call memory_recall
	memResp := sendAndRead(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"memory_recall","arguments":{"query":"staging deploy","top_k":3}}}`)
	if memResp.Error != nil {
		t.Fatalf("memory_recall rpc error: %+v", memResp.Error)
	}
	if mem.lastQuery != "staging deploy" || mem.lastTopK != 3 {
		t.Fatalf("unexpected memory search args: query=%q topK=%d", mem.lastQuery, mem.lastTopK)
	}
	if !strings.Contains(string(memResp.Result), "Deployed staging service") {
		t.Fatalf("expected recalled memory in %s", memResp.Result)
	}

	// 6. tools/call screen_capture, input_click, browser_open
	screenResp := sendAndRead(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"screen_capture","arguments":{}}}`)
	expectedB64 := base64.StdEncoding.EncodeToString([]byte("fake-png"))
	if !strings.Contains(string(screenResp.Result), expectedB64) {
		t.Fatalf("expected base64 png in %s", screenResp.Result)
	}

	_ = sendAndRead(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"input_click","arguments":{"x":42,"y":84}}}`)
	if in.clickedX != 42 || in.clickedY != 84 {
		t.Fatalf("expected click (42,84), got (%d,%d)", in.clickedX, in.clickedY)
	}

	missingClick := sendAndRead(`{"jsonrpc":"2.0","id":61,"method":"tools/call","params":{"name":"input_click","arguments":{"x":42}}}`)
	if !strings.Contains(string(missingClick.Result), `"isError":true`) {
		t.Fatalf("expected isError for missing y in input_click, got %s", missingClick.Result)
	}

	missingType := sendAndRead(`{"jsonrpc":"2.0","id":62,"method":"tools/call","params":{"name":"input_type","arguments":{}}}`)
	if !strings.Contains(string(missingType.Result), `"isError":true`) {
		t.Fatalf("expected isError for missing text in input_type, got %s", missingType.Result)
	}

	_ = sendAndRead(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"browser_open","arguments":{"url":"https://example.com"}}}`)
	if br.openedURL != "https://example.com" {
		t.Fatalf("expected opened url https://example.com, got %q", br.openedURL)
	}

	// 7. unknown method & invalid JSON
	unknownResp := sendAndRead(`{"jsonrpc":"2.0","id":8,"method":"unknown/method"}`)
	if unknownResp.Error == nil || unknownResp.Error.Code != constants.JSONRPCMethodNotFound {
		t.Fatalf("expected method not found error, got %+v", unknownResp.Error)
	}

	parseResp := sendAndRead(`{bad-json`)
	if parseResp.Error == nil || parseResp.Error.Code != constants.JSONRPCParseError {
		t.Fatalf("expected parse error, got %+v", parseResp.Error)
	}

	_ = inW.Close()
	_ = outW.Close()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve returned unexpected error: %v", err)
	}
}
