package audio

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/IlucielI/computer-voice-agent/internal/config"
	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

type tokenSpan struct {
	word  string
	start int
	end   int
}

// WakeWordMatcher matches a configured wake word and aliases as a case/punctuation-insensitive prefix.
type WakeWordMatcher struct {
	patterns [][]string
}

// NewWakeWordMatcher constructs a matcher from a primary wake word and optional aliases.
func NewWakeWordMatcher(wakeWord string, aliases []string) *WakeWordMatcher {
	raw := make([]string, 0, 1+len(aliases))
	if strings.TrimSpace(wakeWord) != "" {
		raw = append(raw, wakeWord)
	}
	raw = append(raw, aliases...)

	patterns := make([][]string, 0, len(raw))
	for _, phrase := range raw {
		tokens := tokenizeWords(phrase)
		if len(tokens) == 0 {
			continue
		}
		words := make([]string, len(tokens))
		for i, t := range tokens {
			words[i] = t.word
		}
		patterns = append(patterns, words)
	}

	sort.SliceStable(patterns, func(i, j int) bool {
		if len(patterns[i]) != len(patterns[j]) {
			return len(patterns[i]) > len(patterns[j])
		}
		return strings.Join(patterns[i], " ") > strings.Join(patterns[j], " ")
	})

	return &WakeWordMatcher{patterns: patterns}
}

// Match checks whether transcript begins with a wake word or alias.
// If matched, it strips the wake word and leading punctuation/whitespace and returns the remainder.
func (m *WakeWordMatcher) Match(transcript string) (bool, string) {
	trimmed := strings.TrimSpace(transcript)
	if trimmed == "" || len(m.patterns) == 0 {
		return false, trimmed
	}

	tokens := tokenizeWords(transcript)
	for _, pattern := range m.patterns {
		endIdx := tokensFindSequence(tokens, pattern)
		if endIdx < 0 {
			continue
		}
		cutPos := tokens[endIdx].end
		remainder := trimLeadingPunctAndSpace(transcript[cutPos:])
		return true, remainder
	}

	return false, trimmed
}

func tokensFindSequence(tokens []tokenSpan, pattern []string) int {
	if len(tokens) < len(pattern) || len(pattern) == 0 {
		return -1
	}
	for start := 0; start <= len(tokens)-len(pattern); start++ {
		if tokensMatchAt(tokens[start:], pattern) {
			return start + len(pattern) - 1
		}
	}
	return -1
}

func tokensMatchAt(tokens []tokenSpan, pattern []string) bool {
	for i, want := range pattern {
		if tokens[i].word != want {
			return false
		}
	}
	return true
}

func tokenizeWords(input string) []tokenSpan {
	var spans []tokenSpan
	inWord := false
	wordStart := 0

	for idx, r := range input {
		isWordChar := unicode.IsLetter(r) || unicode.IsDigit(r)
		if isWordChar && !inWord {
			inWord = true
			wordStart = idx
			continue
		}
		if !isWordChar && inWord {
			spans = append(spans, tokenSpan{
				word:  strings.ToLower(input[wordStart:idx]),
				start: wordStart,
				end:   idx,
			})
			inWord = false
		}
	}

	if inWord {
		spans = append(spans, tokenSpan{
			word:  strings.ToLower(input[wordStart:]),
			start: wordStart,
			end:   len(input),
		})
	}
	return spans
}

func trimLeadingPunctAndSpace(s string) string {
	return strings.TrimSpace(strings.TrimLeftFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	}))
}

// VoicePipelineConfig configures a VoicePipeline instance.
type VoicePipelineConfig struct {
	Audio             config.AudioConfig
	Recorder          Recorder
	Player            Player
	VAD               VAD
	Verifier          SpeakerVerifier
	Transcriber       Transcriber
	HangoverFrames    int
	MinSpeechRMS      float64
	FollowUpDuration  time.Duration
	EchoGuardDuration time.Duration
	OnCommand         func(ctx context.Context, command string)
	OnInterrupt       func()
	OnStateChange     func(state constants.AgentState)
	OnDebugLog        func(msg string, args ...any)
}

// VoicePipeline orchestrates VAD segmentation, speaker verification, STT, wake-word matching, and barge-in.
type VoicePipeline struct {
	cfg               config.AudioConfig
	recorder          Recorder
	player            Player
	vad               VAD
	verifier          SpeakerVerifier
	transcriber       Transcriber
	matcher           *WakeWordMatcher
	hangoverFrames    int
	minSpeechRMS      float64
	followUpDuration  time.Duration
	echoGuardDuration time.Duration
	onCommand         func(ctx context.Context, command string)
	onInterrupt       func()
	onStateChange     func(state constants.AgentState)
	onDebugLog        func(msg string, args ...any)

	mu             sync.RWMutex
	state          constants.AgentState
	muted          bool
	followUpUntil  time.Time
	echoGuardUntil time.Time
	resetPending   bool

	inSpeech      bool
	silenceFrames int
	speechBuf     []byte
}

// NewVoicePipeline validates dependencies and constructs a VoicePipeline.
func NewVoicePipeline(cfg VoicePipelineConfig) (*VoicePipeline, error) {
	if cfg.Recorder == nil {
		return nil, fmt.Errorf("voice pipeline requires non-nil Recorder")
	}
	if cfg.VAD == nil {
		return nil, fmt.Errorf("voice pipeline requires non-nil VAD")
	}
	if cfg.Transcriber == nil {
		return nil, fmt.Errorf("voice pipeline requires non-nil Transcriber")
	}

	verifier := cfg.Verifier
	if verifier == nil {
		verifier = NewNoopSpeakerVerifier()
	}

	hangover := cfg.HangoverFrames
	if hangover <= 0 {
		hangover = constants.DefaultVADHangoverFrames
	}

	followUp := resolveFollowUpDuration(cfg.FollowUpDuration, cfg.Audio.FollowUpSeconds)
	audioCfg := normalizeAudioConfig(cfg.Audio)

	return &VoicePipeline{
		cfg:               audioCfg,
		recorder:          cfg.Recorder,
		player:            cfg.Player,
		vad:               cfg.VAD,
		verifier:          verifier,
		transcriber:       cfg.Transcriber,
		matcher:           NewWakeWordMatcher(audioCfg.WakeWord, audioCfg.WakeWordAliases),
		hangoverFrames:    hangover,
		minSpeechRMS:      cfg.MinSpeechRMS,
		followUpDuration:  followUp,
		echoGuardDuration: cfg.EchoGuardDuration,
		onCommand:         cfg.OnCommand,
		onInterrupt:       cfg.OnInterrupt,
		onStateChange:     cfg.OnStateChange,
		onDebugLog:        cfg.OnDebugLog,
		state:             constants.StateIdle,
	}, nil
}

func resolveFollowUpDuration(explicit time.Duration, seconds int) time.Duration {
	if explicit > 0 {
		return explicit
	}
	if seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	return time.Duration(constants.DefaultFollowUpSeconds) * time.Second
}

func normalizeAudioConfig(cfg config.AudioConfig) config.AudioConfig {
	if cfg.BargeInMode == "" {
		cfg.BargeInMode = constants.BargeInSTTKeyword
	}
	if cfg.STTModel == "" {
		cfg.STTModel = constants.DefaultSTTModel
	}
	if cfg.WakeWord == "" {
		cfg.WakeWord = constants.DefaultWakeWord
	}
	return cfg
}

// State returns the pipeline's current agent state.
func (p *VoicePipeline) State() constants.AgentState {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.state
}

// SetState updates the pipeline state and notifies OnStateChange if it changed.
func (p *VoicePipeline) SetState(next constants.AgentState) {
	p.mu.Lock()
	changed := p.state != next
	wasSpeaking := p.state == constants.StateSpeaking
	p.state = next
	if next == constants.StateSpeaking || next == constants.StateThinking || next == constants.StateActing {
		p.resetPending = true
	}
	if wasSpeaking && next != constants.StateSpeaking && p.echoGuardDuration > 0 {
		p.resetPending = true
		p.echoGuardUntil = time.Now().Add(p.echoGuardDuration)
	}
	cb := p.onStateChange
	p.mu.Unlock()

	if changed && cb != nil {
		cb(next)
	}
}

// SetMuted enables or disables microphone frame processing.
func (p *VoicePipeline) SetMuted(muted bool) {
	p.mu.Lock()
	p.muted = muted
	p.mu.Unlock()
}

// IsMuted reports whether microphone frame processing is currently muted.
func (p *VoicePipeline) IsMuted() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.muted
}

// OpenFollowUpWindow enters StateListening and accepts follow-up utterances without repeating the wake word.
func (p *VoicePipeline) OpenFollowUpWindow() {
	p.mu.Lock()
	p.followUpUntil = time.Now().Add(p.followUpDuration)
	if p.echoGuardDuration > 0 {
		p.echoGuardUntil = time.Now().Add(p.echoGuardDuration)
	}
	p.resetPending = true
	p.mu.Unlock()
	p.SetState(constants.StateListening)
	p.debugLog("follow_up_window_opened", "duration_ms", p.followUpDuration.Milliseconds())
}

func (p *VoicePipeline) isFollowUpActive() bool {
	p.mu.Lock()
	active := !p.followUpUntil.IsZero() && time.Now().Before(p.followUpUntil)
	expired := !p.followUpUntil.IsZero() && !active && p.state == constants.StateListening
	if expired {
		p.followUpUntil = time.Time{}
		p.state = constants.StateIdle
	}
	cb := p.onStateChange
	p.mu.Unlock()

	if expired && cb != nil {
		cb(constants.StateIdle)
	}
	return active
}

func (p *VoicePipeline) clearFollowUpWindow() {
	p.mu.Lock()
	p.followUpUntil = time.Time{}
	p.mu.Unlock()
}

// Run captures audio frames and processes speech segments until ctx is canceled or the stream closes.
func (p *VoicePipeline) Run(ctx context.Context) error {
	frames, err := p.recorder.Stream(ctx)
	if err != nil {
		return fmt.Errorf("start recorder stream: %w", err)
	}
	p.debugLog("voice pipeline started", "stt_model", p.cfg.STTModel, "wake_word", p.cfg.WakeWord)
	loggedFirst := false

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case frame, ok := <-frames:
			if !ok {
				p.flushRemaining(ctx)
				return ctx.Err()
			}
			if !loggedFirst {
				loggedFirst = true
				_, peak, rms, _ := normalizePCMForSTT(frame)
				p.debugLog("first audio frame", "bytes", len(frame), "peak", peak, "rms", int(rms))
			}
			p.handleFrame(ctx, frame)
		}
	}
}

func (p *VoicePipeline) flushRemaining(ctx context.Context) {
	if !p.inSpeech || len(p.speechBuf) == 0 || ctx.Err() != nil {
		return
	}
	fromSpeaking := p.State() == constants.StateSpeaking
	pcm := p.flushSpeechBuffer()
	p.processSegment(ctx, pcm, fromSpeaking)
}

func (p *VoicePipeline) consumeResetAndCheckSkip() (reset bool, skip bool) {
	p.mu.Lock()
	reset = p.resetPending
	p.resetPending = false
	inEchoGuard := !p.echoGuardUntil.IsZero() && time.Now().Before(p.echoGuardUntil)
	busy := p.state == constants.StateThinking || p.state == constants.StateActing
	p.mu.Unlock()
	return reset, inEchoGuard || busy
}

func (p *VoicePipeline) handleFrame(ctx context.Context, frame []byte) {
	reset, skip := p.consumeResetAndCheckSkip()
	if reset && p.inSpeech {
		p.flushSpeechBuffer()
	}
	if p.IsMuted() || skip {
		if p.inSpeech {
			p.flushSpeechBuffer()
		}
		return
	}

	isSpeech := p.vad.IsSpeech(frame)
	if p.State() == constants.StateSpeaking {
		p.handleSpeakingFrame(ctx, frame, isSpeech)
		return
	}

	if isSpeech {
		if !p.inSpeech {
			p.debugLog("vad speech started")
		}
		p.inSpeech = true
		p.silenceFrames = 0
		p.speechBuf = append(p.speechBuf, frame...)
		if len(p.speechBuf) >= constants.DefaultMaxSpeechBytes {
			pcm := p.flushSpeechBuffer()
			p.processSegment(ctx, pcm, false)
		}
		return
	}

	if !p.inSpeech {
		return
	}

	p.speechBuf = append(p.speechBuf, frame...)
	p.silenceFrames++
	if p.silenceFrames < p.hangoverFrames {
		return
	}

	pcm := p.flushSpeechBuffer()
	p.processSegment(ctx, pcm, false)
}

func (p *VoicePipeline) handleSpeakingFrame(ctx context.Context, frame []byte, isSpeech bool) {
	if p.cfg.BargeInMode == constants.BargeInHotkeyOnly {
		return
	}

	if p.cfg.BargeInMode == constants.BargeInVADImmediate {
		if !isSpeech {
			return
		}
		p.triggerInterrupt()
		p.inSpeech = true
		p.silenceFrames = 0
		p.speechBuf = append(p.speechBuf, frame...)
		return
	}

	if isSpeech {
		if !p.inSpeech {
			p.debugLog("vad speech started")
		}
		p.inSpeech = true
		p.silenceFrames = 0
		p.speechBuf = append(p.speechBuf, frame...)
		if len(p.speechBuf) >= constants.DefaultMaxSpeechBytes {
			pcm := p.flushSpeechBuffer()
			p.processSegment(ctx, pcm, false)
		}
		return
	}

	if !p.inSpeech {
		return
	}

	p.speechBuf = append(p.speechBuf, frame...)
	p.silenceFrames++
	if p.silenceFrames < p.hangoverFrames {
		return
	}

	pcm := p.flushSpeechBuffer()
	p.processSegment(ctx, pcm, true)
}

func (p *VoicePipeline) flushSpeechBuffer() []byte {
	pcm := p.speechBuf
	p.speechBuf = nil
	p.inSpeech = false
	p.silenceFrames = 0
	return pcm
}

func (p *VoicePipeline) triggerInterrupt() {
	p.debugLog("barge_in_triggered", "barge_in_mode", string(p.cfg.BargeInMode))
	p.SetState(constants.StateListening)
	if p.onInterrupt != nil {
		p.onInterrupt()
	}
}

func (p *VoicePipeline) debugLog(msg string, args ...any) {
	if p.onDebugLog != nil {
		p.onDebugLog(msg, args...)
	}
}

func (p *VoicePipeline) processSegment(ctx context.Context, pcm []byte, fromSpeaking bool) {
	if len(pcm) == 0 || ctx.Err() != nil {
		return
	}
	normPCM, peak, rms, gain := normalizePCMForSTT(pcm)
	bytesPerSec := int64(constants.AudioSampleRate * constants.AudioChannels * (constants.AudioBitsPerSample / 8))
	audioMs := int64(len(pcm)) * 1000 / bytesPerSec
	p.debugLog("vad speech segment", "pcm_bytes", len(pcm), "audio_ms", audioMs, "from_speaking", fromSpeaking, "peak", peak, "rms", int(rms), "gain", fmt.Sprintf("%.2fx", gain))

	verified, err := p.verifier.Verify(ctx, pcm)
	if err != nil || !verified {
		p.debugLog("speaker verification rejected", "err", err)
		return
	}

	wav := EncodePCMToWAV(normPCM, constants.AudioSampleRate, constants.AudioChannels, constants.AudioBitsPerSample)
	sttStart := time.Now()
	transcript, err := p.transcriber.Transcribe(ctx, wav, p.cfg.STTModel)
	sttMs := time.Since(sttStart).Milliseconds()
	if err != nil {
		p.debugLog("stt error", "stt_ms", sttMs, "err", err)
		return
	}

	transcript = strings.TrimSpace(transcript)
	p.debugLog("stt transcript", "stt_ms", sttMs, "text", transcript)
	if transcript == "" {
		return
	}

	if fromSpeaking {
		p.triggerInterrupt()
	}

	p.handleTranscript(ctx, transcript, fromSpeaking)
}

func (p *VoicePipeline) handleTranscript(ctx context.Context, transcript string, fromBargeIn bool) {
	matched, remainder := p.matcher.Match(transcript)
	if matched {
		p.debugLog("wake word matched", "remainder", remainder)
		p.handleWakeMatched(ctx, remainder)
		return
	}

	if !fromBargeIn && !p.isFollowUpActive() {
		p.debugLog("wake word not matched", "text", transcript)
		return
	}

	p.clearFollowUpWindow()
	if p.onCommand != nil {
		p.onCommand(ctx, transcript)
	}
}

func (p *VoicePipeline) handleWakeMatched(ctx context.Context, remainder string) {
	if remainder == "" {
		p.playListeningEarcon(ctx)
		p.OpenFollowUpWindow()
		return
	}

	p.clearFollowUpWindow()
	if p.onCommand != nil {
		p.onCommand(ctx, remainder)
	}
}

func (p *VoicePipeline) playListeningEarcon(ctx context.Context) {
	if p.player == nil {
		return
	}
	chime, err := SynthesizeChimeWAV(constants.EarconListening)
	if err != nil {
		return
	}
	_ = p.player.Play(ctx, chime)
}

func normalizePCMForSTT(pcm []byte) ([]byte, int, float64, float64) {
	samples := len(pcm) / 2
	if samples == 0 {
		return pcm, 0, 0, 1.0
	}

	var peak int
	var sumSq float64
	for i := 0; i < samples; i++ {
		val := int(int16(binary.LittleEndian.Uint16(pcm[i*2 : i*2+2]))) // #nosec G115 -- signed 16-bit PCM sample
		absVal := val
		if absVal < 0 {
			absVal = -absVal
		}
		if absVal > peak {
			peak = absVal
		}
		sumSq += float64(val) * float64(val)
	}
	rms := math.Sqrt(sumSq / float64(samples))

	if peak < 120 || peak >= 16384 {
		return pcm, peak, rms, 1.0
	}

	gain := 20000.0 / float64(peak)
	if gain > 16.0 {
		gain = 16.0
	}

	out := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		val := float64(int16(binary.LittleEndian.Uint16(pcm[i*2:i*2+2]))) * gain // #nosec G115 -- signed 16-bit PCM sample
		if val > 32767 {
			val = 32767
		} else if val < -32768 {
			val = -32768
		}
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(int16(val))) // #nosec G115 -- clamped to int16 bounds
	}
	return out, peak, rms, gain
}
