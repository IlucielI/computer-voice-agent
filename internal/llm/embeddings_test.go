package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/llm"
)

func TestOpenAIClient_CreateEmbeddings_SingleBatch(t *testing.T) {
	var capturedPath string
	var capturedAuth string
	var capturedModel string
	var capturedInput []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("unmarshal request: %v", err)
		}
		capturedModel = req.Model
		capturedInput = req.Input

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"index":1,"embedding":[0.2,0.3]},{"index":0,"embedding":[0.1,0.9]}]}`))
	}))
	defer srv.Close()

	client := llm.NewOpenAIClient(srv.URL, "embed-key", "gpt-4o-mini")
	vecs, err := client.CreateEmbeddings(context.Background(), []string{"first", "second"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if capturedPath != constants.EndpointEmbeddings {
		t.Errorf("expected path %q, got %q", constants.EndpointEmbeddings, capturedPath)
	}
	if capturedAuth != "Bearer embed-key" {
		t.Errorf("expected auth header 'Bearer embed-key', got %q", capturedAuth)
	}
	if capturedModel != constants.DefaultEmbeddingModel {
		t.Errorf("expected default embedding model %q, got %q", constants.DefaultEmbeddingModel, capturedModel)
	}
	if len(capturedInput) != 2 || capturedInput[0] != "first" || capturedInput[1] != "second" {
		t.Errorf("unexpected input payload: %v", capturedInput)
	}
	if len(vecs) != 2 {
		t.Fatalf("expected 2 vectors, got %d", len(vecs))
	}
	if vecs[0][0] != 0.1 || vecs[1][0] != 0.2 {
		t.Errorf("expected index-ordered vectors, got %v", vecs)
	}
}

func TestOpenAIClient_CreateEmbeddings_MultiBatchOrderPreservation(t *testing.T) {
	const total = 125 // 3 batches: 50, 50, 25
	var batchCalls atomic.Int32
	var inFlight atomic.Int32
	var maxConcurrent atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			prev := maxConcurrent.Load()
			if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)

		batchCalls.Add(1)
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("unmarshal request: %v", err)
		}

		// Stagger first batch longer than later batches to verify parallel order preservation.
		if len(req.Input) > 0 && req.Input[0] == "item-0" {
			time.Sleep(40 * time.Millisecond)
		} else {
			time.Sleep(10 * time.Millisecond)
		}

		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		// Return items in reverse order within each batch as well.
		items := make([]item, 0, len(req.Input))
		for i := len(req.Input) - 1; i >= 0; i-- {
			numStr := strings.TrimPrefix(req.Input[i], "item-")
			val, _ := strconv.Atoi(numStr)
			items = append(items, item{
				Index:     i,
				Embedding: []float32{float32(val), float32(val) + 0.5},
			})
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": items})
	}))
	defer srv.Close()

	texts := make([]string, total)
	for i := range texts {
		texts[i] = fmt.Sprintf("item-%d", i)
	}

	client := llm.NewOpenAIClient(
		srv.URL,
		"key",
		"gpt-4o-mini",
		llm.WithEmbeddingModel("custom-embed"),
		llm.WithMaxEmbeddingWorkers(4),
	)

	vecs, err := client.CreateEmbeddings(context.Background(), texts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if batchCalls.Load() != 3 {
		t.Errorf("expected 3 batch calls, got %d", batchCalls.Load())
	}
	if maxConcurrent.Load() < 2 {
		t.Errorf("expected parallel execution (>=2 concurrent), got %d", maxConcurrent.Load())
	}
	if len(vecs) != total {
		t.Fatalf("expected %d embeddings, got %d", total, len(vecs))
	}
	for i, vec := range vecs {
		if len(vec) != 2 || vec[0] != float32(i) || vec[1] != float32(i)+0.5 {
			t.Fatalf("order mismatch at index %d: got %v", i, vec)
		}
	}
}

func TestOpenAIClient_CreateEmbeddings_ContextCancellation(t *testing.T) {
	started := make(chan struct{})
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-done:
		}
	}))
	defer srv.Close()
	defer close(done)

	client := llm.NewOpenAIClient(srv.URL, "key", "gpt-4o-mini")
	ctx, cancel := context.WithCancel(context.Background())

	errCh := make(chan error, 1)
	go func() {
		_, err := client.CreateEmbeddings(ctx, []string{"one", "two"})
		errCh <- err
	}()

	<-started
	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("CreateEmbeddings did not abort promptly on context cancellation")
	}
}

func TestOpenAIClient_CreateEmbeddings_EmptyInput(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer srv.Close()

	client := llm.NewOpenAIClient(srv.URL, "key", "gpt-4o-mini")
	vecs, err := client.CreateEmbeddings(context.Background(), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(vecs) != 0 {
		t.Fatalf("expected empty result, got %v", vecs)
	}
	if called {
		t.Fatal("expected no HTTP request for empty input")
	}
}
