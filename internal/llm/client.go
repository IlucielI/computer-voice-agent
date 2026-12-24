// Package llm provides an OpenAI-compatible client for chat/vision planning, STT, and TTS.
package llm

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/templates"
)

// Client defines the unified OpenAI-compatible AI interface.
type Client interface {
	Plan(ctx context.Context, systemPrompt, userPrompt string, screenshotPNG []byte) (string, error)
	Transcribe(ctx context.Context, wavAudio []byte, model string) (string, error)
	Speak(ctx context.Context, text, model, voice string) ([]byte, error)
}

// ClientOption configures optional behavior on OpenAIClient.
type ClientOption func(*OpenAIClient)

// WithVisionModel sets the primary model used when a screenshot is attached.
func WithVisionModel(model string) ClientOption {
	return func(c *OpenAIClient) {
		c.visionModel = strings.TrimSpace(model)
	}
}

// WithFallbackModels sets ordered fallback models for text planning requests.
func WithFallbackModels(models ...string) ClientOption {
	return func(c *OpenAIClient) {
		c.fallbackModels = cleanModelList(models)
	}
}

// WithVisionFallbackModels sets ordered fallback models for vision planning requests.
func WithVisionFallbackModels(models ...string) ClientOption {
	return func(c *OpenAIClient) {
		c.visionFallbackModels = cleanModelList(models)
	}
}

// WithActionSchema enables structured JSON schema output (response_format) on Plan calls.
func WithActionSchema(schemaRaw []byte) ClientOption {
	return func(c *OpenAIClient) {
		if len(schemaRaw) > 0 && json.Valid(schemaRaw) {
			c.actionSchema = json.RawMessage(append([]byte(nil), schemaRaw...))
		}
	}
}

// WithSTTLanguage sets the default language hint sent to /audio/transcriptions.
func WithSTTLanguage(lang string) ClientOption {
	return func(c *OpenAIClient) {
		c.sttLanguage = strings.TrimSpace(lang)
	}
}

// WithTTSFormat sets the default response_format ("wav" or "pcm") for /audio/speech.
func WithTTSFormat(format string) ClientOption {
	return func(c *OpenAIClient) {
		if trimmed := strings.TrimSpace(format); trimmed != "" {
			c.ttsFormat = trimmed
		}
	}
}

// WithTimeout sets the HTTP client timeout.
func WithTimeout(timeout time.Duration) ClientOption {
	return func(c *OpenAIClient) {
		if timeout > 0 {
			c.httpClient.Timeout = timeout
		}
	}
}

// WithEmbeddingModel sets the model used for /embeddings requests.
func WithEmbeddingModel(model string) ClientOption {
	return func(c *OpenAIClient) {
		if trimmed := strings.TrimSpace(model); trimmed != "" {
			c.embeddingModel = trimmed
		}
	}
}

// WithMaxEmbeddingWorkers sets the maximum parallel worker count for batched embeddings.
func WithMaxEmbeddingWorkers(workers int) ClientOption {
	return func(c *OpenAIClient) {
		if workers > 0 {
			c.maxEmbeddingWorkers = workers
		}
	}
}

// WithHTTPClient replaces the underlying HTTP client.
func WithHTTPClient(hc *http.Client) ClientOption {
	return func(c *OpenAIClient) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

// WithRetry configures retry attempts and base backoff delay for 429/5xx responses.
func WithRetry(maxAttempts int, baseDelay time.Duration) ClientOption {
	return func(c *OpenAIClient) {
		if maxAttempts > 0 {
			c.maxAttempts = maxAttempts
		}
		if baseDelay > 0 {
			c.retryBaseDelay = baseDelay
		}
	}
}

// WithLogger attaches a structured logging callback for model attempts, fallbacks, retries, and latencies.
func WithLogger(fn func(level, msg string, args ...any)) ClientOption {
	return func(c *OpenAIClient) {
		c.logFn = fn
	}
}

// OpenAIClient implements Client against any OpenAI-compatible base_url.
type OpenAIClient struct {
	baseURL              string
	apiKey               string
	model                string
	fallbackModels       []string
	visionModel          string
	visionFallbackModels []string
	embeddingModel       string
	maxEmbeddingWorkers  int
	actionSchema         json.RawMessage
	sttLanguage          string
	ttsFormat            string
	maxAttempts          int
	retryBaseDelay       time.Duration
	httpClient           *http.Client
	logFn                func(level, msg string, args ...any)
}

// NewOpenAIClient constructs an OpenAI-compatible client.
func NewOpenAIClient(baseURL, apiKey, model string, opts ...ClientOption) *OpenAIClient {
	c := &OpenAIClient{
		baseURL:             strings.TrimRight(baseURL, "/"),
		apiKey:              apiKey,
		model:               strings.TrimSpace(model),
		embeddingModel:      constants.DefaultEmbeddingModel,
		maxEmbeddingWorkers: constants.DefaultMaxEmbeddingWorkers,
		ttsFormat:           constants.DefaultTTSFormat,
		maxAttempts:         constants.DefaultLLMMaxAttempts,
		retryBaseDelay:      time.Duration(constants.DefaultLLMRetryBaseMs) * time.Millisecond,
		httpClient: &http.Client{
			Timeout: constants.DefaultLLMTimeoutSeconds * time.Second,
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// NewOpenAIClientFromConfig builds an OpenAIClient from ProviderConfig with the embedded agent_action schema.
func NewOpenAIClientFromConfig(cfg config.ProviderConfig, opts ...ClientOption) (*OpenAIClient, error) {
	schemaRaw, err := templates.LoadSchema(constants.SchemaAgentAction)
	if err != nil {
		return nil, fmt.Errorf("load action schema: %w", err)
	}

	baseOpts := []ClientOption{
		WithVisionModel(cfg.VisionModel),
		WithFallbackModels(cfg.FallbackModels...),
		WithVisionFallbackModels(cfg.VisionFallbackModels...),
		WithEmbeddingModel(cfg.EmbeddingModel),
		WithMaxEmbeddingWorkers(cfg.MaxEmbeddingWorkers),
		WithActionSchema(schemaRaw),
	}
	if cfg.TimeoutSeconds > 0 {
		baseOpts = append(baseOpts, WithTimeout(time.Duration(cfg.TimeoutSeconds)*time.Second))
	}
	baseOpts = append(baseOpts, opts...)

	return NewOpenAIClient(cfg.BaseURL, cfg.APIKey, cfg.Model, baseOpts...), nil
}

type chatRequest struct {
	Model          string          `json:"model"`
	Messages       []chatMessage   `json:"messages"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type contentPart struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	ImageURL *imageURLPart `json:"image_url,omitempty"`
}

type imageURLPart struct {
	URL string `json:"url"`
}

type responseFormat struct {
	Type       string          `json:"type"`
	JSONSchema *jsonSchemaSpec `json:"json_schema,omitempty"`
}

type jsonSchemaSpec struct {
	Name   string          `json:"name"`
	Strict bool            `json:"strict"`
	Schema json.RawMessage `json:"schema"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

type transcriptionResponse struct {
	Text string `json:"text"`
}

type speechRequest struct {
	Model          string `json:"model"`
	Voice          string `json:"voice"`
	Input          string `json:"input"`
	ResponseFormat string `json:"response_format"`
}

type upstreamError struct {
	endpoint   string
	statusCode int
	body       string
}

func (e *upstreamError) Error() string {
	return fmt.Sprintf("upstream %s returned %d: %s", e.endpoint, e.statusCode, e.body)
}

// Plan sends a chat or multimodal vision planning request to /chat/completions with ordered model fallback.
func (c *OpenAIClient) Plan(ctx context.Context, systemPrompt, userPrompt string, screenshotPNG []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	models := c.modelsForPlan(len(screenshotPNG) > 0)
	if len(models) == 0 {
		return "", fmt.Errorf("no llm model configured")
	}

	messages := buildPlanMessages(systemPrompt, userPrompt, screenshotPNG)
	respFmt := c.buildResponseFormat()
	attempts := c.effectiveMaxAttempts()

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			delay := computeBackoffDelay(c.effectiveRetryBaseDelay(), attempt-1)
			c.log(constants.LogLevelWarn, "llm retry", "attempt", attempt, "delay_ms", delay.Milliseconds(), "err", lastErr)
			if err := sleepDuration(ctx, delay); err != nil {
				return "", err
			}
		}
		reply, retryable, err := c.planRound(ctx, models, messages, respFmt)
		if err == nil {
			return reply, nil
		}
		lastErr = err
		if !retryable {
			return "", err
		}
	}

	return "", fmt.Errorf("all models failed: %w", lastErr)
}

func (c *OpenAIClient) planRound(ctx context.Context, models []string, messages []chatMessage, respFmt *responseFormat) (string, bool, error) {
	var lastErr error
	for i, model := range models {
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		c.log(constants.LogLevelDebug, "llm attempt", "model", model)
		start := time.Now()
		reply, err := c.planWithModel(ctx, model, messages, respFmt)
		if err == nil {
			c.log(constants.LogLevelDebug, "llm plan completed", "model", model, "plan_ms", time.Since(start).Milliseconds())
			return reply, false, nil
		}
		lastErr = err
		if !isRetryableError(err) {
			return "", false, err
		}
		if i+1 < len(models) {
			c.log(constants.LogLevelWarn, "llm fallback", "from_model", model, "to_model", models[i+1], "err", err)
		}
	}
	return "", isRetryableHTTPStatusErr(lastErr), lastErr
}

func (c *OpenAIClient) planWithModel(ctx context.Context, model string, messages []chatMessage, respFmt *responseFormat) (string, error) {
	payload := chatRequest{
		Model:          model,
		Messages:       messages,
		ResponseFormat: respFmt,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal chat request: %w", err)
	}
	raw, err := c.postJSON(ctx, constants.EndpointChatCompletions, body)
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

func (c *OpenAIClient) modelsForPlan(hasScreenshot bool) []string {
	if hasScreenshot && c.visionModel != "" {
		return mergeModels(c.visionModel, c.visionFallbackModels)
	}
	return mergeModels(c.model, c.fallbackModels)
}

func (c *OpenAIClient) buildResponseFormat() *responseFormat {
	if len(c.actionSchema) == 0 {
		return nil
	}
	return &responseFormat{
		Type: constants.ResponseFormatJSONSchema,
		JSONSchema: &jsonSchemaSpec{
			Name:   constants.SchemaAgentAction,
			Strict: false,
			Schema: c.actionSchema,
		},
	}
}

func buildPlanMessages(systemPrompt, userPrompt string, screenshotPNG []byte) []chatMessage {
	var userContent any = userPrompt
	if len(screenshotPNG) > 0 {
		encoded := base64.StdEncoding.EncodeToString(screenshotPNG)
		userContent = []contentPart{
			{Type: constants.ContentTypeText, Text: userPrompt},
			{
				Type: constants.ContentTypeImageURL,
				ImageURL: &imageURLPart{
					URL: constants.DataURLPNGPrefix + encoded,
				},
			},
		}
	}

	return []chatMessage{
		{Role: constants.RoleSystem, Content: systemPrompt},
		{Role: constants.RoleUser, Content: userContent},
	}
}

// Transcribe sends WAV audio to /audio/transcriptions using the configured default language.
func (c *OpenAIClient) Transcribe(ctx context.Context, wavAudio []byte, model string) (string, error) {
	return c.TranscribeWithLanguage(ctx, wavAudio, model, c.sttLanguage)
}

// TranscribeWithLanguage sends WAV audio as multipart/form-data to /audio/transcriptions.
func (c *OpenAIClient) TranscribeWithLanguage(ctx context.Context, wavAudio []byte, model, language string) (string, error) {
	if len(wavAudio) == 0 {
		return "", fmt.Errorf("empty audio payload")
	}
	if strings.TrimSpace(model) == "" {
		model = constants.DefaultSTTModel
	}

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	part, err := writer.CreateFormFile(constants.MultipartFieldFile, constants.MultipartAudioFilename)
	if err != nil {
		return "", fmt.Errorf("create multipart file: %w", err)
	}
	if _, err := part.Write(wavAudio); err != nil {
		return "", fmt.Errorf("write multipart audio: %w", err)
	}
	if err := writer.WriteField(constants.MultipartFieldModel, model); err != nil {
		return "", fmt.Errorf("write multipart model: %w", err)
	}
	if lang := strings.TrimSpace(language); lang != "" {
		if err := writer.WriteField(constants.MultipartFieldLanguage, lang); err != nil {
			return "", fmt.Errorf("write multipart language: %w", err)
		}
	}
	if err := writer.Close(); err != nil {
		return "", fmt.Errorf("close multipart writer: %w", err)
	}

	start := time.Now()
	raw, err := c.doPostWithRetry(ctx, constants.EndpointAudioTranscriptions, writer.FormDataContentType(), buf.Bytes())
	sttMs := time.Since(start).Milliseconds()
	if err != nil {
		c.log(constants.LogLevelWarn, "llm transcribe failed", "model", model, "stt_ms", sttMs, "err", err)
		return "", err
	}
	var resp transcriptionResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", fmt.Errorf("decode transcription response: %w", err)
	}
	c.log(constants.LogLevelInfo, "llm transcribe", "model", model, "stt_ms", sttMs, "text_len", len(resp.Text))
	return resp.Text, nil
}

// Speak synthesizes TTS audio via /audio/speech using the configured default format.
func (c *OpenAIClient) Speak(ctx context.Context, text, model, voice string) ([]byte, error) {
	return c.SpeakWithFormat(ctx, text, model, voice, c.ttsFormat)
}

// SpeakWithFormat synthesizes TTS audio via /audio/speech with an explicit response_format ("wav" or "pcm").
func (c *OpenAIClient) SpeakWithFormat(ctx context.Context, text, model, voice, format string) ([]byte, error) {
	if strings.TrimSpace(format) == "" {
		format = constants.DefaultTTSFormat
	}
	payload := speechRequest{
		Model:          model,
		Voice:          voice,
		Input:          text,
		ResponseFormat: format,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal speech request: %w", err)
	}
	start := time.Now()
	raw, err := c.postJSONWithRetry(ctx, constants.EndpointAudioSpeech, body)
	ttsMs := time.Since(start).Milliseconds()
	if err != nil {
		c.log(constants.LogLevelWarn, "llm speak failed", "model", model, "tts_ms", ttsMs, "err", err)
		return nil, err
	}
	c.log(constants.LogLevelInfo, "llm speak", "model", model, "tts_ms", ttsMs, "audio_bytes", len(raw))
	return raw, nil
}

func (c *OpenAIClient) postJSON(ctx context.Context, endpoint string, body []byte) ([]byte, error) {
	return c.doPost(ctx, endpoint, "application/json", body)
}

func (c *OpenAIClient) postJSONWithRetry(ctx context.Context, endpoint string, body []byte) ([]byte, error) {
	return c.doPostWithRetry(ctx, endpoint, "application/json", body)
}

func (c *OpenAIClient) doPostWithRetry(ctx context.Context, endpoint, contentType string, body []byte) ([]byte, error) {
	attempts := c.effectiveMaxAttempts()
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			delay := computeBackoffDelay(c.effectiveRetryBaseDelay(), attempt-1)
			c.log(constants.LogLevelWarn, "llm retry", "endpoint", endpoint, "attempt", attempt, "delay_ms", delay.Milliseconds(), "err", lastErr)
			if err := sleepDuration(ctx, delay); err != nil {
				return nil, err
			}
		}
		raw, err := c.doPost(ctx, endpoint, contentType, body)
		if err == nil {
			return raw, nil
		}
		lastErr = err
		if !isRetryableHTTPStatusErr(err) {
			return nil, err
		}
	}
	return nil, lastErr
}

func (c *OpenAIClient) log(level, msg string, args ...any) {
	if c.logFn != nil {
		c.logFn(level, msg, args...)
	}
}

func (c *OpenAIClient) doPost(ctx context.Context, endpoint, contentType string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request %s: %w", endpoint, err)
	}
	req.Header.Set("Content-Type", contentType)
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
		return nil, &upstreamError{
			endpoint:   endpoint,
			statusCode: resp.StatusCode,
			body:       strings.TrimSpace(string(raw)),
		}
	}
	return raw, nil
}

func isRetryableError(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var upErr *upstreamError
	if errors.As(err, &upErr) {
		return upErr.statusCode == http.StatusTooManyRequests || upErr.statusCode >= http.StatusInternalServerError
	}
	return true
}

func isRetryableHTTPStatusErr(err error) bool {
	var upErr *upstreamError
	if errors.As(err, &upErr) {
		return upErr.statusCode == http.StatusTooManyRequests || upErr.statusCode >= http.StatusInternalServerError
	}
	return false
}

func (c *OpenAIClient) effectiveMaxAttempts() int {
	if c.maxAttempts > 0 {
		return c.maxAttempts
	}
	return constants.DefaultLLMMaxAttempts
}

func (c *OpenAIClient) effectiveRetryBaseDelay() time.Duration {
	if c.retryBaseDelay > 0 {
		return c.retryBaseDelay
	}
	return time.Duration(constants.DefaultLLMRetryBaseMs) * time.Millisecond
}

func computeBackoffDelay(baseDelay time.Duration, attempt int) time.Duration {
	delay := baseDelay << attempt
	jitterMax := delay / 2
	if jitterMax > 0 {
		if n, err := rand.Int(rand.Reader, big.NewInt(int64(jitterMax))); err == nil {
			delay += time.Duration(n.Int64())
		}
	}
	return delay
}

func sleepDuration(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func cleanModelList(models []string) []string {
	out := make([]string, 0, len(models))
	for _, m := range models {
		if trimmed := strings.TrimSpace(m); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func mergeModels(primary string, fallbacks []string) []string {
	out := make([]string, 0, 1+len(fallbacks))
	if trimmed := strings.TrimSpace(primary); trimmed != "" {
		out = append(out, trimmed)
	}
	return append(out, cleanModelList(fallbacks)...)
}
