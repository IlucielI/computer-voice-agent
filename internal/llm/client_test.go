package llm_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IlucielI/computer-voice-agent/internal/llm"
)

func TestOpenAIClient_Plan(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"respond\",\"thought\":\"ok\",\"text\":\"Siap!\"}"}}]}`))
	}))
	defer srv.Close()

	client := llm.NewOpenAIClient(srv.URL, "test-key", "gpt-4o")
	reply, err := client.Plan(context.Background(), "system", "halo", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if reply == "" {
		t.Fatal("expected non-empty reply")
	}
}
