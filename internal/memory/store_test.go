package memory_test

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/IlucielI/computer-voice-agent/internal/memory"
)

type stubEmbedder struct {
	mu      sync.Mutex
	inputs  []string
	vectors map[string][]float32
}

func (s *stubEmbedder) CreateEmbeddings(_ context.Context, texts []string) ([][]float32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]float32, len(texts))
	for i, text := range texts {
		s.inputs = append(s.inputs, text)
		if vec, ok := s.vectors[text]; ok {
			out[i] = vec
			continue
		}
		out[i] = []float32{1, 0, 0}
	}
	return out, nil
}

func TestSQLiteStore_SaveSearchAndThreshold(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "memory.db")
	emb := &stubEmbedder{
		vectors: map[string][]float32{
			"user prefers dark mode in vscode": {1, 0, 0},
			"deployed api service to staging":  {0.9, 0.4358899, 0}, // cosine sim ~0.9 -> dist ~0.1
			"bought groceries at supermarket":  {0, 1, 0},           // cosine sim 0 -> dist 1.0
			"vscode theme preference":          {1, 0, 0},
		},
	}

	store, err := memory.NewSQLiteStore(dbPath, emb)
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	if err := store.SaveEpisodic(ctx, "user prefers dark mode in vscode", []string{"prefs", "vscode"}); err != nil {
		t.Fatalf("SaveEpisodic 1: %v", err)
	}
	if err := store.SaveEpisodic(ctx, "deployed api service to staging", []string{"deploy"}); err != nil {
		t.Fatalf("SaveEpisodic 2: %v", err)
	}
	if err := store.SaveEpisodic(ctx, "bought groceries at supermarket", []string{"personal"}); err != nil {
		t.Fatalf("SaveEpisodic 3: %v", err)
	}

	// Search with maxDistance=0.45 and topK=1 should return only the exact match.
	top1, err := store.Search(ctx, "vscode theme preference", 1, 0.45)
	if err != nil {
		t.Fatalf("Search top1: %v", err)
	}
	if len(top1) != 1 {
		t.Fatalf("expected 1 match, got %d", len(top1))
	}
	if top1[0].Summary != "user prefers dark mode in vscode" {
		t.Errorf("unexpected top match: %q", top1[0].Summary)
	}
	if top1[0].Distance > 0.001 {
		t.Errorf("expected ~0 distance for identical vector, got %f", top1[0].Distance)
	}

	// Search with topK=5 and maxDistance=0.45 should return 2 matches (groceries has dist 1.0 > 0.45).
	results, err := store.Search(ctx, "vscode theme preference", 5, 0.45)
	if err != nil {
		t.Fatalf("Search top5: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 matches within maxDistance 0.45, got %d", len(results))
	}
	if results[0].Distance > results[1].Distance {
		t.Errorf("expected results sorted ascending by distance, got %f > %f", results[0].Distance, results[1].Distance)
	}
}

func TestSQLiteStore_ScrubsSecretsBeforeEmbeddingAndStorage(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "memory.db")
	emb := &stubEmbedder{
		vectors: map[string][]float32{},
	}

	store, err := memory.NewSQLiteStore(dbPath, emb)
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	rawSummary := "configured API_KEY=supersecret123 with Bearer tok_abc999 and sk-livekey123456"
	if err := store.SaveEpisodic(ctx, rawSummary, []string{"API_KEY=tagsecret"}); err != nil {
		t.Fatalf("SaveEpisodic: %v", err)
	}

	emb.mu.Lock()
	embeddedInputs := append([]string(nil), emb.inputs...)
	emb.mu.Unlock()

	if len(embeddedInputs) != 1 {
		t.Fatalf("expected 1 embedding call, got %d", len(embeddedInputs))
	}
	for _, secret := range []string{"supersecret123", "tok_abc999", "sk-livekey123456"} {
		if strings.Contains(embeddedInputs[0], secret) {
			t.Errorf("secret %q leaked into embedder input: %q", secret, embeddedInputs[0])
		}
	}

	results, err := store.Search(ctx, "configured", 5, 0.5)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 stored memory, got %d", len(results))
	}
	for _, secret := range []string{"supersecret123", "tok_abc999", "sk-livekey123456"} {
		if strings.Contains(results[0].Summary, secret) {
			t.Errorf("secret %q leaked into stored summary: %q", secret, results[0].Summary)
		}
	}
	if len(results[0].Tags) != 1 || strings.Contains(results[0].Tags[0], "tagsecret") {
		t.Errorf("expected scrubbed tag, got %v", results[0].Tags)
	}
}

func TestSQLiteStore_ClearWithoutEmbedder(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "memory.db")
	emb := &stubEmbedder{}

	store, err := memory.NewSQLiteStore(dbPath, emb)
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	ctx := context.Background()
	if err := store.SaveEpisodic(ctx, "remember this task", nil); err != nil {
		t.Fatalf("SaveEpisodic: %v", err)
	}
	_ = store.Close()

	// Re-open without embedder (simulating `computer-voice-agent memory clear`).
	clearStore, err := memory.NewSQLiteStore(dbPath, nil)
	if err != nil {
		t.Fatalf("NewSQLiteStore nil embedder: %v", err)
	}
	if err := clearStore.Clear(ctx); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	_ = clearStore.Close()

	verifyStore, err := memory.NewSQLiteStore(dbPath, emb)
	if err != nil {
		t.Fatalf("re-open store: %v", err)
	}
	defer func() { _ = verifyStore.Close() }()

	results, err := verifyStore.Search(ctx, "remember", 5, 0.5)
	if err != nil {
		t.Fatalf("Search after Clear: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("expected 0 memories after Clear, got %d", len(results))
	}
}

func TestSQLiteStore_RejectsEmptyPath(t *testing.T) {
	if _, err := memory.NewSQLiteStore("   ", nil); err == nil {
		t.Fatal("expected error for empty dbPath")
	}
}
