package browser

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

var (
	_ Driver        = (*CDPDriver)(nil)
	_ TextExtractor = (*CDPDriver)(nil)
)

func TestResolveDebuggerURL(t *testing.T) {
	t.Parallel()

	t.Run("returns websocket debugger url from valid json", func(t *testing.T) {
		t.Parallel()
		const expectedWS = "ws://127.0.0.1:9222/devtools/browser/abc-123"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != constants.CDPVersionPath {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Browser":"Chrome/120.0","webSocketDebuggerUrl":"` + expectedWS + `"}`))
		}))
		defer srv.Close()

		got, err := resolveDebuggerURL(context.Background(), srv.URL, srv.Client())
		if err != nil {
			t.Fatalf("resolveDebuggerURL returned unexpected error: %v", err)
		}
		if got != expectedWS {
			t.Fatalf("got %q, want %q", got, expectedWS)
		}
	})

	t.Run("fails on non-200 status", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer srv.Close()

		if _, err := resolveDebuggerURL(context.Background(), srv.URL, srv.Client()); err == nil {
			t.Fatal("expected error for non-200 status, got nil")
		}
	})

	t.Run("fails on invalid json", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{not-json`))
		}))
		defer srv.Close()

		if _, err := resolveDebuggerURL(context.Background(), srv.URL, srv.Client()); err == nil {
			t.Fatal("expected error for invalid json, got nil")
		}
	})

	t.Run("fails when webSocketDebuggerUrl is empty", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"Browser":"Chrome/120.0"}`))
		}))
		defer srv.Close()

		if _, err := resolveDebuggerURL(context.Background(), srv.URL, srv.Client()); err == nil {
			t.Fatal("expected error for empty webSocketDebuggerUrl, got nil")
		}
	})

	t.Run("honors canceled context", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if _, err := resolveDebuggerURL(ctx, "http://127.0.0.1:9222", nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})
}

func TestNormalizeURL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "valid https", input: "https://example.com/path?q=1", want: "https://example.com/path?q=1"},
		{name: "valid http trimmed", input: "  http://localhost:8080/health  ", want: "http://localhost:8080/health"},
		{name: "normalizes schemeless host", input: "example.com/docs", want: "https://example.com/docs"},
		{name: "normalizes schemeless host with port", input: "localhost:8080", want: "https://localhost:8080"},
		{name: "normalizes schemeless host with port and path", input: "localhost:8080/api", want: "https://localhost:8080/api"},
		{name: "rejects empty string", input: "", wantErr: true},
		{name: "rejects whitespace only", input: "   ", wantErr: true},
		{name: "rejects internal whitespace", input: "https://example.com/hello world", wantErr: true},
		{name: "rejects ftp scheme", input: "ftp://example.com/file", wantErr: true},
		{name: "rejects javascript scheme", input: "javascript:alert(1)", wantErr: true},
		{name: "rejects file scheme", input: "file:///etc/passwd", wantErr: true},
		{name: "rejects empty host", input: "https://", wantErr: true},
		{name: "rejects malformed url", input: "://bad", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := normalizeURL(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %q", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCDPDriverCanceledContextBeforeLaunch(t *testing.T) {
	t.Parallel()

	driver := NewCDPDriver(config.BrowserConfig{CDPPort: 0, Headless: true})
	if driver.cfg.CDPPort != constants.DefaultCDPPort {
		t.Fatalf("expected default CDPPort %d, got %d", constants.DefaultCDPPort, driver.cfg.CDPPort)
	}
	defer func() {
		if err := driver.Close(); err != nil {
			t.Fatalf("Close on uninitialized driver returned error: %v", err)
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := driver.Open(ctx, "https://example.com"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Open: expected context.Canceled, got %v", err)
	}
	if err := driver.Click(ctx, "#submit"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Click: expected context.Canceled, got %v", err)
	}
	if err := driver.Type(ctx, "#input", "hello"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Type: expected context.Canceled, got %v", err)
	}
	if _, err := driver.ExtractText(ctx, "#title"); !errors.Is(err, context.Canceled) {
		t.Fatalf("ExtractText: expected context.Canceled, got %v", err)
	}
}

func TestCDPDriverValidationErrors(t *testing.T) {
	t.Parallel()

	driver := NewCDPDriver(config.BrowserConfig{Headless: true})
	ctx := context.Background()

	if err := driver.Open(ctx, ""); err == nil {
		t.Fatal("expected error for empty URL")
	}
	if err := driver.Click(ctx, "  "); err == nil {
		t.Fatal("expected error for empty selector in Click")
	}
	if err := driver.Type(ctx, "", "text"); err == nil {
		t.Fatal("expected error for empty selector in Type")
	}
	if _, err := driver.ExtractText(ctx, " "); err == nil {
		t.Fatal("expected error for empty selector in ExtractText")
	}
	if err := driver.Close(); err != nil {
		t.Fatalf("unexpected error on Close: %v", err)
	}
	if err := driver.Open(ctx, "https://example.com"); err == nil {
		t.Fatal("expected error when calling Open on closed driver")
	}
}
