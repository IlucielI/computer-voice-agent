package audio

import (
	"context"
	"encoding/binary"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

func TestNoopSpeakerVerifier(t *testing.T) {
	v := NewNoopSpeakerVerifier()
	ok, err := v.Verify(context.Background(), []byte{1, 2, 3, 4})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Fatal("expected NoopSpeakerVerifier to return true")
	}
}

func TestSynthesizeChimeWAV(t *testing.T) {
	kinds := []constants.EarconKind{
		constants.EarconListening,
		constants.EarconAck,
		constants.EarconError,
	}

	for _, kind := range kinds {
		wav, err := SynthesizeChimeWAV(kind)
		if err != nil {
			t.Fatalf("SynthesizeChimeWAV(%s) error: %v", kind, err)
		}
		if len(wav) <= 44 {
			t.Fatalf("SynthesizeChimeWAV(%s) returned too few bytes: %d", kind, len(wav))
		}
		if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
			t.Fatalf("SynthesizeChimeWAV(%s) missing RIFF/WAVE header", kind)
		}
		if string(wav[12:16]) != "fmt " || string(wav[36:40]) != "data" {
			t.Fatalf("SynthesizeChimeWAV(%s) missing fmt/data chunks", kind)
		}
		channels := binary.LittleEndian.Uint16(wav[22:24])
		sampleRate := binary.LittleEndian.Uint32(wav[24:28])
		bits := binary.LittleEndian.Uint16(wav[34:36])
		dataSize := binary.LittleEndian.Uint32(wav[40:44])

		if channels != constants.AudioChannels || sampleRate != constants.AudioSampleRate || bits != constants.AudioBitsPerSample {
			t.Fatalf("unexpected WAV format: ch=%d rate=%d bits=%d", channels, sampleRate, bits)
		}
		if int(dataSize) != len(wav)-44 {
			t.Fatalf("dataSize=%d does not match payload len=%d", dataSize, len(wav)-44)
		}
	}

	if _, err := SynthesizeChimeWAV(constants.EarconKind("unknown")); err == nil {
		t.Fatal("expected error for unknown earcon kind")
	}
}

func TestAckCache(t *testing.T) {
	dir := t.TempDir()
	cache := NewAckCache(dir)

	if cache.Dir() != dir {
		t.Fatalf("expected dir %s, got %s", dir, cache.Dir())
	}

	_, hit, err := cache.Get("tts-1", "alloy", "wav", "Siap.")
	if err != nil {
		t.Fatalf("cache miss returned error: %v", err)
	}
	if hit {
		t.Fatal("expected cache miss on empty dir")
	}

	payload := []byte("RIFFmockwavdata")
	if err := cache.Put("tts-1", "alloy", "wav", "Siap.", payload); err != nil {
		t.Fatalf("cache Put failed: %v", err)
	}

	got, hit, err := cache.Get("tts-1", "alloy", "wav", "Siap.")
	if err != nil {
		t.Fatalf("cache Get failed: %v", err)
	}
	if !hit {
		t.Fatal("expected cache hit after Put")
	}
	if string(got) != string(payload) {
		t.Fatalf("expected %q, got %q", payload, got)
	}
}

func TestWakeWordMatcher(t *testing.T) {
	matcher := NewWakeWordMatcher("hey agent", []string{"computer", "hey computer agent"})

	tests := []struct {
		name      string
		input     string
		wantMatch bool
		wantRem   string
	}{
		{
			name:      "1-breath with punctuation",
			input:     "Hey, agent! open the terminal",
			wantMatch: true,
			wantRem:   "open the terminal",
		},
		{
			name:      "2-breath wake word only",
			input:     "Hey agent.",
			wantMatch: true,
			wantRem:   "",
		},
		{
			name:      "alias match",
			input:     "Computer: check git status",
			wantMatch: true,
			wantRem:   "check git status",
		},
		{
			name:      "longer alias takes precedence",
			input:     "Hey computer agent, list files",
			wantMatch: true,
			wantRem:   "list files",
		},
		{
			name:      "word boundary prevents partial prefix match",
			input:     "Hey agentic workflow",
			wantMatch: false,
			wantRem:   "Hey agentic workflow",
		},
		{
			name:      "unrelated speech",
			input:     "please open the browser",
			wantMatch: false,
			wantRem:   "please open the browser",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			matched, rem := matcher.Match(tc.input)
			if matched != tc.wantMatch || rem != tc.wantRem {
				t.Fatalf("Match(%q) = (%v, %q), want (%v, %q)", tc.input, matched, rem, tc.wantMatch, tc.wantRem)
			}
		})
	}
}

func TestWebRTCVAD(t *testing.T) {
	vad, err := NewWebRTCVAD(constants.AudioSampleRate, constants.DefaultVADMode)
	if err != nil {
		t.Fatalf("NewWebRTCVAD failed: %v", err)
	}
	defer func() { _ = vad.Close() }()

	// 20ms frame at 16kHz = 320 samples = 640 bytes.
	silence := make([]byte, constants.AudioFrameBytes)
	if vad.IsSpeech(silence) {
		t.Fatal("expected silence frame to be classified as non-speech")
	}

	// Invalid frame size should safely return false.
	if vad.IsSpeech([]byte{1, 2, 3}) {
		t.Fatal("expected invalid frame size to return false")
	}

	// Synthesize a multi-formant speech-like frame (fundamental + formants) to trigger VAD.
	speechFrame := make([]byte, constants.AudioFrameBytes)
	for i := 0; i < constants.AudioFrameBytes/2; i++ {
		ts := float64(i) / float64(constants.AudioSampleRate)
		val := 0.5*math.Sin(2*math.Pi*180*ts) +
			0.3*math.Sin(2*math.Pi*550*ts) +
			0.2*math.Sin(2*math.Pi*1400*ts)
		sample := int16(val * 0.6 * math.MaxInt16)
		binary.LittleEndian.PutUint16(speechFrame[i*2:], uint16(sample))
	}

	// Feed a few frames so internal VAD hangover/energy state settles.
	detected := false
	for i := 0; i < 5; i++ {
		if vad.IsSpeech(speechFrame) {
			detected = true
			break
		}
	}
	if !detected {
		t.Fatal("expected speech-like multi-formant frame to trigger WebRTCVAD")
	}
}

type mockRecorder struct {
	frames chan []byte
}

func (m *mockRecorder) Stream(ctx context.Context) (<-chan []byte, error) {
	out := make(chan []byte, 16)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case f, ok := <-m.frames:
				if !ok {
					return
				}
				out <- f
			}
		}
	}()
	return out, nil
}

type mockVAD struct{}

func (m *mockVAD) IsSpeech(frame []byte) bool {
	for _, b := range frame {
		if b != 0 {
			return true
		}
	}
	return false
}

type mockPlayer struct {
	mu    sync.Mutex
	plays [][]byte
}

func (m *mockPlayer) Play(_ context.Context, audioBytes []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.plays = append(m.plays, audioBytes)
	return nil
}

func (m *mockPlayer) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.plays)
}

type mockTranscriber struct {
	mu      sync.Mutex
	results []string
	calls   int
}

func (m *mockTranscriber) Transcribe(_ context.Context, _ []byte, _ string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := m.calls
	m.calls++
	if idx < len(m.results) {
		return m.results[idx], nil
	}
	return "", nil
}

func (m *mockTranscriber) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

type mockVerifier struct {
	allow bool
}

func (m *mockVerifier) Verify(_ context.Context, _ []byte) (bool, error) {
	return m.allow, nil
}

func speechAndSilenceSegment(frames chan<- []byte, hangover int) {
	speech := make([]byte, constants.AudioFrameBytes)
	speech[0] = 1
	silence := make([]byte, constants.AudioFrameBytes)

	frames <- speech
	for i := 0; i < hangover; i++ {
		frames <- silence
	}
}

func TestVoicePipeline_OneBreathAndTwoBreath(t *testing.T) {
	rec := &mockRecorder{frames: make(chan []byte, 32)}
	player := &mockPlayer{}
	stt := &mockTranscriber{
		results: []string{
			"Hey, agent! open terminal",
			"Hey agent",
			"list files",
		},
	}

	var mu sync.Mutex
	var commands []string
	cmdCh := make(chan string, 4)

	pipeline, err := NewVoicePipeline(VoicePipelineConfig{
		Audio: config.AudioConfig{
			WakeWord:        "hey agent",
			FollowUpSeconds: 5,
			BargeInMode:     constants.BargeInSTTKeyword,
		},
		Recorder:       rec,
		Player:         player,
		VAD:            &mockVAD{},
		Verifier:       NewNoopSpeakerVerifier(),
		Transcriber:    stt,
		HangoverFrames: 2,
		OnCommand: func(_ context.Context, cmd string) {
			mu.Lock()
			commands = append(commands, cmd)
			mu.Unlock()
			cmdCh <- cmd
		},
	})
	if err != nil {
		t.Fatalf("NewVoicePipeline failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- pipeline.Run(ctx)
	}()

	// 1-breath command.
	speechAndSilenceSegment(rec.frames, 2)
	select {
	case cmd := <-cmdCh:
		if cmd != "open terminal" {
			t.Fatalf("expected 1-breath command %q, got %q", "open terminal", cmd)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for 1-breath command")
	}

	// 2-breath: wake word only -> earcon + StateListening -> follow-up command without wake word.
	speechAndSilenceSegment(rec.frames, 2)
	// Wait briefly for StateListening and earcon.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pipeline.State() == constants.StateListening && player.count() == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pipeline.State() != constants.StateListening {
		t.Fatalf("expected StateListening after wake word, got %s", pipeline.State())
	}
	if player.count() != 1 {
		t.Fatalf("expected 1 earcon playback, got %d", player.count())
	}

	speechAndSilenceSegment(rec.frames, 2)
	select {
	case cmd := <-cmdCh:
		if cmd != "list files" {
			t.Fatalf("expected 2-breath command %q, got %q", "list files", cmd)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for 2-breath follow-up command")
	}

	cancel()
	<-done
}

func TestVoicePipeline_SpeakerVerifierBlocksUnverified(t *testing.T) {
	rec := &mockRecorder{frames: make(chan []byte, 16)}
	stt := &mockTranscriber{results: []string{"Hey agent, delete everything"}}

	var gotCmd bool
	pipeline, err := NewVoicePipeline(VoicePipelineConfig{
		Audio:          config.AudioConfig{WakeWord: "hey agent"},
		Recorder:       rec,
		VAD:            &mockVAD{},
		Verifier:       &mockVerifier{allow: false},
		Transcriber:    stt,
		HangoverFrames: 2,
		OnCommand: func(_ context.Context, _ string) {
			gotCmd = true
		},
	})
	if err != nil {
		t.Fatalf("NewVoicePipeline failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- pipeline.Run(ctx) }()

	speechAndSilenceSegment(rec.frames, 2)
	close(rec.frames)
	<-done
	cancel()

	if stt.callCount() != 0 {
		t.Fatalf("expected STT not to be called for unverified speaker, got %d", stt.callCount())
	}
	if gotCmd {
		t.Fatal("expected OnCommand not to be called for unverified speaker")
	}
}

func TestVoicePipeline_BargeInModes(t *testing.T) {
	t.Run("vad_immediate", func(t *testing.T) {
		rec := &mockRecorder{frames: make(chan []byte, 16)}
		stt := &mockTranscriber{results: []string{"stop"}}
		interruptCh := make(chan struct{}, 1)

		pipeline, err := NewVoicePipeline(VoicePipelineConfig{
			Audio: config.AudioConfig{
				WakeWord:    "hey agent",
				BargeInMode: constants.BargeInVADImmediate,
			},
			Recorder:       rec,
			VAD:            &mockVAD{},
			Transcriber:    stt,
			HangoverFrames: 2,
			OnInterrupt: func() {
				interruptCh <- struct{}{}
			},
		})
		if err != nil {
			t.Fatalf("NewVoicePipeline failed: %v", err)
		}
		pipeline.SetState(constants.StateSpeaking)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() { _ = pipeline.Run(ctx) }()

		speech := make([]byte, constants.AudioFrameBytes)
		speech[0] = 1
		rec.frames <- speech

		select {
		case <-interruptCh:
		case <-time.After(2 * time.Second):
			t.Fatal("expected immediate interrupt on VAD speech in vad_immediate mode")
		}
	})

	t.Run("stt_keyword_ignores_empty_and_interrupts_on_speech", func(t *testing.T) {
		rec := &mockRecorder{frames: make(chan []byte, 16)}
		stt := &mockTranscriber{results: []string{"", "stop now"}}
		interruptCh := make(chan struct{}, 2)

		pipeline, err := NewVoicePipeline(VoicePipelineConfig{
			Audio: config.AudioConfig{
				WakeWord:    "hey agent",
				BargeInMode: constants.BargeInSTTKeyword,
			},
			Recorder:       rec,
			VAD:            &mockVAD{},
			Transcriber:    stt,
			HangoverFrames: 2,
			OnInterrupt: func() {
				interruptCh <- struct{}{}
			},
		})
		if err != nil {
			t.Fatalf("NewVoicePipeline failed: %v", err)
		}
		pipeline.SetState(constants.StateSpeaking)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- pipeline.Run(ctx) }()

		// First segment returns empty STT -> no interrupt.
		speechAndSilenceSegment(rec.frames, 2)
		// Second segment returns "stop now" -> triggers interrupt.
		speechAndSilenceSegment(rec.frames, 2)
		close(rec.frames)
		<-done

		if len(interruptCh) != 1 {
			t.Fatalf("expected exactly 1 interrupt, got %d", len(interruptCh))
		}
	})

	t.Run("hotkey_only_ignores_voice", func(t *testing.T) {
		rec := &mockRecorder{frames: make(chan []byte, 16)}
		stt := &mockTranscriber{results: []string{"stop"}}
		interrupted := false

		pipeline, err := NewVoicePipeline(VoicePipelineConfig{
			Audio: config.AudioConfig{
				WakeWord:    "hey agent",
				BargeInMode: constants.BargeInHotkeyOnly,
			},
			Recorder:       rec,
			VAD:            &mockVAD{},
			Transcriber:    stt,
			HangoverFrames: 2,
			OnInterrupt: func() {
				interrupted = true
			},
		})
		if err != nil {
			t.Fatalf("NewVoicePipeline failed: %v", err)
		}
		pipeline.SetState(constants.StateSpeaking)

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- pipeline.Run(ctx) }()

		speechAndSilenceSegment(rec.frames, 2)
		close(rec.frames)
		<-done
		cancel()

		if interrupted {
			t.Fatal("expected hotkey_only mode to ignore voice barge-in")
		}
	})
}

func TestParseAudioPayload(t *testing.T) {
	raw := []byte{1, 2, 3, 4}
	pcm, rate, ch, _, err := parseAudioPayload(raw, 16000, 1)
	if err != nil {
		t.Fatalf("raw pcm unexpected error: %v", err)
	}
	if len(pcm) != 4 || rate != 16000 || ch != 1 {
		t.Fatalf("unexpected raw pcm metadata: len=%d rate=%d ch=%d", len(pcm), rate, ch)
	}

	wav := EncodePCMToWAV([]byte{10, 20, 30, 40}, 24000, 1, 16)
	pcm, rate, ch, _, err = parseAudioPayload(wav, 16000, 1)
	if err != nil {
		t.Fatalf("wav unexpected error: %v", err)
	}
	if len(pcm) != 4 || rate != 24000 || ch != 1 {
		t.Fatalf("unexpected wav metadata: len=%d rate=%d ch=%d", len(pcm), rate, ch)
	}

	if !isMP3Payload([]byte{'I', 'D', '3', 0x03, 0x00}) || !isMP3Payload([]byte{0xFF, 0xFB, 0x90, 0x00}) {
		t.Fatal("expected ID3 and MPEG frame sync to be detected as MP3")
	}

	if _, _, _, _, err := parseAudioPayload([]byte{'I', 'D', '3', 0x03}, 16000, 1); err == nil {
		t.Fatal("expected error for truncated MP3 payload")
	}
}

func TestDrainFixedFrames(t *testing.T) {
	var pending []byte
	pending = append(pending, make([]byte, 1024)...) // e.g. PipeWire 512-sample callback
	frames, pending := drainFixedFrames(pending, 640)
	if len(frames) != 1 || len(frames[0]) != 640 || len(pending) != 384 {
		t.Fatalf("unexpected first drain: frames=%d rem=%d", len(frames), len(pending))
	}

	pending = append(pending, make([]byte, 1024)...)
	frames, pending = drainFixedFrames(pending, 640)
	if len(frames) != 2 || len(pending) != 128 {
		t.Fatalf("unexpected second drain: frames=%d rem=%d", len(frames), len(pending))
	}
}

func TestVoicePipeline_DebugLogs(t *testing.T) {
	rec := &mockRecorder{frames: make(chan []byte, 16)}
	stt := &mockTranscriber{results: []string{"hey agent"}}

	var mu sync.Mutex
	var logs []string
	pipeline, err := NewVoicePipeline(VoicePipelineConfig{
		Audio:            config.AudioConfig{WakeWord: "hey agent", BargeInMode: constants.BargeInSTTKeyword},
		Recorder:         rec,
		VAD:              &mockVAD{},
		Transcriber:      stt,
		HangoverFrames:   2,
		FollowUpDuration: 200 * time.Millisecond,
		OnDebugLog: func(msg string, args ...any) {
			mu.Lock()
			defer mu.Unlock()
			var b strings.Builder
			b.WriteString(msg)
			for i := 0; i+1 < len(args); i += 2 {
				b.WriteString(" ")
				b.WriteString(args[i].(string))
			}
			logs = append(logs, b.String())
		},
	})
	if err != nil {
		t.Fatalf("NewVoicePipeline failed: %v", err)
	}

	pipeline.SetState(constants.StateSpeaking)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- pipeline.Run(ctx) }()

	speechAndSilenceSegment(rec.frames, 2)
	close(rec.frames)
	<-done

	mu.Lock()
	joined := strings.Join(logs, "\n")
	mu.Unlock()

	for _, want := range []string{
		"vad speech segment pcm_bytes audio_ms from_speaking",
		"stt transcript stt_ms text",
		"barge_in_triggered barge_in_mode",
		"follow_up_window_opened duration_ms",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected debug log %q in:\n%s", want, joined)
		}
	}
}

func TestNormalizePCMForSTT(t *testing.T) {
	pcm := make([]byte, 8)
	binary.LittleEndian.PutUint16(pcm[0:2], uint16(1000))
	binary.LittleEndian.PutUint16(pcm[2:4], uint16(0xFC18)) // -1000

	norm, peak, _, gain := normalizePCMForSTT(pcm)
	if peak != 1000 {
		t.Fatalf("expected peak 1000, got %d", peak)
	}
	if gain <= 1.0 {
		t.Fatalf("expected gain > 1.0 for quiet pcm, got %.2f", gain)
	}
	boosted := int16(binary.LittleEndian.Uint16(norm[0:2])) // #nosec G115 -- test sample
	if boosted < 15000 {
		t.Fatalf("expected boosted sample >= 15000, got %d", boosted)
	}
}
