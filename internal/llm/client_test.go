package llm_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/llm"
	"github.com/IlucielI/computer-voice-agent/internal/templates"
)

func TestOpenAIClient_PlanTextWithSchema(t *testing.T) {
	schemaRaw, err := templates.LoadSchema(constants.SchemaAgentAction)
	if err != nil {
		t.Fatalf("load schema: %v", err)
	}

	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != constants.EndpointChatCompletions {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("unexpected auth header: %q", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if err := json.Unmarshal(body, &captured); err != nil {
			t.Fatalf("unmarshal request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"respond\",\"thought\":\"ok\",\"status\":\"Done\",\"text\":\"Siap!\"}"}}]}`))
	}))
	defer srv.Close()

	cfg := config.Default().LLM
	cfg.BaseURL = srv.URL
	cfg.APIKey = "test-key"
	cfg.Model = "gpt-4o-mini"

	client, err := llm.NewOpenAIClientFromConfig(cfg)
	if err != nil {
		t.Fatalf("NewOpenAIClientFromConfig: %v", err)
	}

	reply, err := client.Plan(context.Background(), "system", "halo", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if reply == "" {
		t.Fatal("expected non-empty reply")
	}

	if captured["model"] != "gpt-4o-mini" {
		t.Errorf("expected model gpt-4o-mini, got %v", captured["model"])
	}

	msgs, ok := captured["messages"].([]any)
	if !ok || len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %v", captured["messages"])
	}
	userMsg, _ := msgs[1].(map[string]any)
	if userMsg["content"] != "halo" {
		t.Errorf("expected string user content 'halo', got %T (%v)", userMsg["content"], userMsg["content"])
	}

	respFmt, ok := captured["response_format"].(map[string]any)
	if !ok {
		t.Fatalf("expected response_format object, got %T", captured["response_format"])
	}
	if respFmt["type"] != constants.ResponseFormatJSONSchema {
		t.Errorf("expected response_format.type=%q, got %v", constants.ResponseFormatJSONSchema, respFmt["type"])
	}
	jsSpec, ok := respFmt["json_schema"].(map[string]any)
	if !ok {
		t.Fatalf("expected json_schema object, got %T", respFmt["json_schema"])
	}
	if jsSpec["name"] != constants.SchemaAgentAction {
		t.Errorf("expected json_schema.name=%q, got %v", constants.SchemaAgentAction, jsSpec["name"])
	}
	if jsSpec["strict"] != false {
		t.Errorf("expected json_schema.strict=false, got %v", jsSpec["strict"])
	}
	if len(schemaRaw) == 0 || jsSpec["schema"] == nil {
		t.Errorf("expected non-nil json_schema.schema")
	}
}

func TestOpenAIClient_PlanVisionMultimodal(t *testing.T) {
	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	expectedURL := constants.DataURLPNGPrefix + base64.StdEncoding.EncodeToString(pngBytes)

	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &captured)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"click\",\"x\":10,\"y\":20}"}}]}`))
	}))
	defer srv.Close()

	client := llm.NewOpenAIClient(
		srv.URL,
		"test-key",
		"gpt-4o-mini",
		llm.WithVisionModel("gpt-4o-vision"),
	)

	reply, err := client.Plan(context.Background(), "system", "klik tombol", pngBytes)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(reply, "click") {
		t.Errorf("unexpected reply: %s", reply)
	}
	if captured["model"] != "gpt-4o-vision" {
		t.Errorf("expected vision model gpt-4o-vision, got %v", captured["model"])
	}

	msgs := captured["messages"].([]any)
	userMsg := msgs[1].(map[string]any)
	parts, ok := userMsg["content"].([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("expected 2 multimodal content parts, got %v", userMsg["content"])
	}

	textPart := parts[0].(map[string]any)
	if textPart["type"] != constants.ContentTypeText || textPart["text"] != "klik tombol" {
		t.Errorf("unexpected text part: %v", textPart)
	}

	imgPart := parts[1].(map[string]any)
	if imgPart["type"] != constants.ContentTypeImageURL {
		t.Errorf("unexpected image part type: %v", imgPart["type"])
	}
	imgURLObj := imgPart["image_url"].(map[string]any)
	if imgURLObj["url"] != expectedURL {
		t.Errorf("expected base64 PNG data URL %q, got %v", expectedURL, imgURLObj["url"])
	}
}

func TestOpenAIClient_PlanFallbackChain(t *testing.T) {
	var triedModels []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &req)
		triedModels = append(triedModels, req.Model)

		if req.Model == "primary-model" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"upstream overloaded"}`))
			return
		}
		if req.Model == "fallback-1" {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"respond\",\"text\":\"recovered\"}"}}]}`))
	}))
	defer srv.Close()

	client := llm.NewOpenAIClient(
		srv.URL,
		"test-key",
		"primary-model",
		llm.WithFallbackModels("fallback-1", "fallback-2"),
	)

	reply, err := client.Plan(context.Background(), "system", "halo", nil)
	if err != nil {
		t.Fatalf("expected fallback to succeed, got error: %v", err)
	}
	if !strings.Contains(reply, "recovered") {
		t.Errorf("unexpected reply: %s", reply)
	}
	expectedOrder := []string{"primary-model", "fallback-1", "fallback-2"}
	if len(triedModels) != len(expectedOrder) {
		t.Fatalf("expected %v, got %v", expectedOrder, triedModels)
	}
	for i, want := range expectedOrder {
		if triedModels[i] != want {
			t.Errorf("model[%d]: want %q, got %q", i, want, triedModels[i])
		}
	}
}

func TestOpenAIClient_PlanNonRetryableError(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid api key"}`))
	}))
	defer srv.Close()

	client := llm.NewOpenAIClient(
		srv.URL,
		"bad-key",
		"primary-model",
		llm.WithFallbackModels("fallback-1"),
	)

	_, err := client.Plan(context.Background(), "system", "halo", nil)
	if err == nil {
		t.Fatal("expected error on 401")
	}
	if calls != 1 {
		t.Errorf("expected 1 call without fallback on 401, got %d", calls)
	}
}

func TestOpenAIClient_TranscribeMultipart(t *testing.T) {
	wantAudio := []byte("RIFF\x00\x00\x00\x00WAVEfmt ")
	var gotModel, gotLang, gotFilename string
	var gotFileBytes []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != constants.EndpointAudioTranscriptions {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("parse multipart: %v", err)
		}
		gotModel = r.FormValue(constants.MultipartFieldModel)
		gotLang = r.FormValue(constants.MultipartFieldLanguage)

		file, hdr, err := r.FormFile(constants.MultipartFieldFile)
		if err != nil {
			t.Fatalf("form file: %v", err)
		}
		defer file.Close()
		gotFilename = hdr.Filename
		gotFileBytes, _ = io.ReadAll(file)

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"buka terminal sekarang"}`))
	}))
	defer srv.Close()

	client := llm.NewOpenAIClient(
		srv.URL,
		"test-key",
		"gpt-4o",
		llm.WithSTTLanguage("id"),
	)

	transcript, err := client.Transcribe(context.Background(), wantAudio, "whisper-1")
	if err != nil {
		t.Fatalf("Transcribe error: %v", err)
	}
	if transcript != "buka terminal sekarang" {
		t.Errorf("unexpected transcript: %q", transcript)
	}
	if gotModel != "whisper-1" {
		t.Errorf("expected model whisper-1, got %q", gotModel)
	}
	if gotLang != "id" {
		t.Errorf("expected language id, got %q", gotLang)
	}
	if gotFilename != constants.MultipartAudioFilename {
		t.Errorf("expected filename %q, got %q", constants.MultipartAudioFilename, gotFilename)
	}
	if !bytes.Equal(gotFileBytes, wantAudio) {
		t.Errorf("uploaded file bytes mismatch: got %x, want %x", gotFileBytes, wantAudio)
	}
}

func TestOpenAIClient_SpeakFormat(t *testing.T) {
	wantAudio := []byte("RIFFfakewavdata")
	var captured struct {
		Model          string `json:"model"`
		Voice          string `json:"voice"`
		Input          string `json:"input"`
		ResponseFormat string `json:"response_format"`
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != constants.EndpointAudioSpeech {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &captured); err != nil {
			t.Fatalf("unmarshal speech request: %v", err)
		}
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(wantAudio)
	}))
	defer srv.Close()

	client := llm.NewOpenAIClient(srv.URL, "test-key", "gpt-4o")

	audioBytes, err := client.Speak(context.Background(), "Siap!", "gpt-4o-mini-tts", "alloy")
	if err != nil {
		t.Fatalf("Speak error: %v", err)
	}
	if !bytes.Equal(audioBytes, wantAudio) {
		t.Errorf("unexpected audio bytes: %q", audioBytes)
	}
	if captured.ResponseFormat != constants.TTSFormatWAV {
		t.Errorf("expected default response_format %q, got %q", constants.TTSFormatWAV, captured.ResponseFormat)
	}
	if captured.Model != "gpt-4o-mini-tts" || captured.Voice != "alloy" || captured.Input != "Siap!" {
		t.Errorf("unexpected speech payload: %+v", captured)
	}

	if _, err := client.SpeakWithFormat(context.Background(), "Halo", "gpt-4o-mini-tts", "alloy", constants.TTSFormatPCM); err != nil {
		t.Fatalf("SpeakWithFormat error: %v", err)
	}
	if captured.ResponseFormat != constants.TTSFormatPCM {
		t.Errorf("expected response_format %q, got %q", constants.TTSFormatPCM, captured.ResponseFormat)
	}
}

func TestOpenAIClient_RetryOn429And5xx(t *testing.T) {
	var planAttempts atomic.Int32
	var transcribeAttempts atomic.Int32
	var speakAttempts atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case constants.EndpointChatCompletions:
			n := planAttempts.Add(1)
			if n < 3 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":"rate limit"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"done\",\"status\":\"ok\"}"}}]}`))
		case constants.EndpointAudioTranscriptions:
			n := transcribeAttempts.Add(1)
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), "wav-bytes") {
				t.Errorf("attempt %d missing multipart wav payload", n)
			}
			if n == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"hello world"}`))
		case constants.EndpointAudioSpeech:
			n := speakAttempts.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			_, _ = w.Write([]byte("RIFF-ok"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := llm.NewOpenAIClient(
		srv.URL,
		"test-key",
		"gpt-4o-mini",
		llm.WithRetry(3, 5*time.Millisecond),
	)

	reply, err := client.Plan(context.Background(), "sys", "usr", nil)
	if err != nil {
		t.Fatalf("Plan retry failed: %v", err)
	}
	if !strings.Contains(reply, "done") || planAttempts.Load() != 3 {
		t.Fatalf("unexpected plan result=%q attempts=%d", reply, planAttempts.Load())
	}

	txt, err := client.Transcribe(context.Background(), []byte("wav-bytes"), "whisper-1")
	if err != nil {
		t.Fatalf("Transcribe retry failed: %v", err)
	}
	if txt != "hello world" || transcribeAttempts.Load() != 2 {
		t.Fatalf("unexpected transcribe result=%q attempts=%d", txt, transcribeAttempts.Load())
	}

	audio, err := client.Speak(context.Background(), "hi", "tts-1", "alloy")
	if err != nil {
		t.Fatalf("Speak retry failed: %v", err)
	}
	if string(audio) != "RIFF-ok" || speakAttempts.Load() != 2 {
		t.Fatalf("unexpected speak result=%q attempts=%d", string(audio), speakAttempts.Load())
	}
}

func TestOpenAIClient_RetryHonorsContextCancelDuringBackoff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	client := llm.NewOpenAIClient(
		srv.URL,
		"test-key",
		"gpt-4o-mini",
		llm.WithRetry(3, 5*time.Second),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()

	_, err := client.Speak(ctx, "hi", "tts-1", "alloy")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded during backoff, got %v", err)
	}
}

func TestOpenAIClient_WithLogger_FallbackRetryAndDurations(t *testing.T) {
	var planCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case constants.EndpointChatCompletions:
			n := planCalls.Add(1)
			if n <= 2 {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"done\",\"status\":\"ok\"}"}}]}`))
		case constants.EndpointAudioTranscriptions:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"hello"}`))
		case constants.EndpointAudioSpeech:
			_, _ = w.Write([]byte("RIFF-audio"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var mu sync.Mutex
	var logs []string
	client := llm.NewOpenAIClient(
		srv.URL,
		"test-key",
		"primary-model",
		llm.WithFallbackModels("fallback-model"),
		llm.WithRetry(2, 5*time.Millisecond),
		llm.WithLogger(func(level, msg string, args ...any) {
			mu.Lock()
			defer mu.Unlock()
			var b strings.Builder
			b.WriteString(level + ":" + msg)
			for i := 0; i+1 < len(args); i += 2 {
				b.WriteString(" ")
				b.WriteString(args[i].(string))
			}
			logs = append(logs, b.String())
		}),
	)

	if _, err := client.Plan(context.Background(), "sys", "usr", nil); err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if _, err := client.Transcribe(context.Background(), []byte("wav"), "whisper-1"); err != nil {
		t.Fatalf("Transcribe failed: %v", err)
	}
	if _, err := client.Speak(context.Background(), "hi", "tts-1", "alloy"); err != nil {
		t.Fatalf("Speak failed: %v", err)
	}

	mu.Lock()
	joined := strings.Join(logs, "\n")
	mu.Unlock()

	for _, want := range []string{
		"debug:llm attempt model",
		"warn:llm fallback from_model to_model err",
		"warn:llm retry attempt delay_ms err",
		"info:llm transcribe model stt_ms text_len",
		"info:llm speak model tts_ms audio_bytes",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected log %q in:\n%s", want, joined)
		}
	}
}
