package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

// Embedder defines the text-to-vector embedding interface aligned with OmniRouteEmbedding.
type Embedder interface {
	CreateEmbeddings(ctx context.Context, texts []string) ([][]float32, error)
}

type embeddingRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type embeddingResponse struct {
	Data []embeddingItem `json:"data"`
}

type embeddingItem struct {
	Index     int       `json:"index"`
	Embedding []float32 `json:"embedding"`
}

type embeddingBatch struct {
	start int
	texts []string
}

// CreateEmbeddings calls POST /embeddings in batches of 50 using an elastic worker pool
// up to MaxEmbeddingWorkers, preserving the exact input order and aborting on ctx.Done().
func (c *OpenAIClient) CreateEmbeddings(ctx context.Context, texts []string) ([][]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(texts) == 0 {
		return nil, nil
	}

	model := c.effectiveEmbeddingModel()
	batches := splitEmbeddingBatches(texts, constants.DefaultEmbeddingBatchSize)
	results := make([][]float32, len(texts))

	workerCount := c.effectiveMaxEmbeddingWorkers()
	if len(batches) < workerCount {
		workerCount = len(batches)
	}

	if err := c.runEmbeddingWorkers(ctx, model, batches, workerCount, results); err != nil {
		return nil, err
	}
	return results, nil
}

func (c *OpenAIClient) runEmbeddingWorkers(
	ctx context.Context,
	model string,
	batches []embeddingBatch,
	workerCount int,
	results [][]float32,
) error {
	batchCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan embeddingBatch, len(batches))
	for _, b := range batches {
		jobs <- b
	}
	close(jobs)

	var (
		wg      sync.WaitGroup
		errOnce sync.Once
		first   error
	)

	setErr := func(err error) {
		errOnce.Do(func() {
			first = err
			cancel()
		})
	}

	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.embeddingWorkerLoop(batchCtx, model, jobs, results, setErr)
		}()
	}

	wg.Wait()
	if first != nil {
		return first
	}
	return ctx.Err()
}

func (c *OpenAIClient) embeddingWorkerLoop(
	ctx context.Context,
	model string,
	jobs <-chan embeddingBatch,
	results [][]float32,
	onErr func(error),
) {
	for {
		select {
		case <-ctx.Done():
			return
		case batch, ok := <-jobs:
			if !ok {
				return
			}
			vecs, err := c.embedBatch(ctx, model, batch.texts)
			if err != nil {
				onErr(err)
				return
			}
			for i, vec := range vecs {
				results[batch.start+i] = vec
			}
		}
	}
}

func (c *OpenAIClient) embedBatch(ctx context.Context, model string, texts []string) ([][]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	body, err := json.Marshal(embeddingRequest{
		Model: model,
		Input: texts,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal embedding request: %w", err)
	}

	raw, err := c.postJSON(ctx, constants.EndpointEmbeddings, body)
	if err != nil {
		return nil, err
	}

	var resp embeddingResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("decode embedding response: %w", err)
	}
	if len(resp.Data) != len(texts) {
		return nil, fmt.Errorf("embedding count mismatch: got %d, want %d", len(resp.Data), len(texts))
	}

	ordered := make([][]float32, len(texts))
	seen := make([]bool, len(texts))
	for _, item := range resp.Data {
		if item.Index < 0 || item.Index >= len(texts) {
			return nil, fmt.Errorf("embedding index %d out of range [0,%d)", item.Index, len(texts))
		}
		if seen[item.Index] {
			return nil, fmt.Errorf("duplicate embedding index %d", item.Index)
		}
		seen[item.Index] = true
		ordered[item.Index] = item.Embedding
	}
	return ordered, nil
}

func (c *OpenAIClient) effectiveEmbeddingModel() string {
	if c.embeddingModel != "" {
		return c.embeddingModel
	}
	return constants.DefaultEmbeddingModel
}

func (c *OpenAIClient) effectiveMaxEmbeddingWorkers() int {
	if c.maxEmbeddingWorkers > 0 {
		return c.maxEmbeddingWorkers
	}
	return constants.DefaultMaxEmbeddingWorkers
}

func splitEmbeddingBatches(texts []string, batchSize int) []embeddingBatch {
	if batchSize <= 0 {
		batchSize = constants.DefaultEmbeddingBatchSize
	}
	batches := make([]embeddingBatch, 0, (len(texts)+batchSize-1)/batchSize)
	for start := 0; start < len(texts); start += batchSize {
		end := start + batchSize
		if end > len(texts) {
			end = len(texts)
		}
		batches = append(batches, embeddingBatch{
			start: start,
			texts: texts[start:end],
		})
	}
	return batches
}
