// Package llm provides an OpenAI-compatible client for chat/vision planning, STT, and TTS.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client defines the unified OpenAI-compatible AI interface.
type Client interface {
	Plan(ctx context.Context, systemPrompt, userPrompt string, screenshotPNG []byte) (string, error)
	Transcribe(ctx context.Context, wavAudio []byte, model string) (string, error)
	Speak(ctx context.Context, text, model, voice string) ([]byte, error)
}

// OpenAIClient implements Client against any OpenAI-compatible base_url.
type OpenAIClient struct {
	baseURL    string
	apiKey     string
	model      string
	httpClient *http.Client
}

// NewOpenAIClient constructs an OpenAI-compatible client.
func NewOpenAIClient(baseURL, apiKey, model string) *OpenAIClient {
	return &OpenAIClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		model:   model,
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
		},
	}
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// Plan sends a chat/vision planning request to /chat/completions.
func (c *OpenAIClient) Plan(ctx context.Context, systemPrompt, userPrompt string, _ []byte) (string, error) {
	payload := chatRequest{
		Model: c.model,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal chat request: %w", err)
	}
	raw, err := c.postJSON(ctx, "/chat/completions", body)
	if err != nil {
		return "", err
	}
	var resp chatResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", fmt.Errorf("decode chat response: %w", err)
	}
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("empty choices from llm")
	}
	return resp.Choices[0].Message.Content, nil
}

// Transcribe sends audio to /audio/transcriptions (placeholder for multipart implementation).
func (c *OpenAIClient) Transcribe(_ context.Context, _ []byte, _ string) (string, error) {
	return "", fmt.Errorf("transcribe not yet wired")
}

// Speak synthesizes TTS audio via /audio/speech.
func (c *OpenAIClient) Speak(ctx context.Context, text, model, voice string) ([]byte, error) {
	payload := map[string]string{
		"model": model,
		"voice": voice,
		"input": text,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal speech request: %w", err)
	}
	return c.postJSON(ctx, "/audio/speech", body)
}

func (c *OpenAIClient) postJSON(ctx context.Context, endpoint string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request %s: %w", endpoint, err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("do request %s: %w", endpoint, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response %s: %w", endpoint, err)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("upstream %s returned %d: %s", endpoint, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}
