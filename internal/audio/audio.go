// Package audio defines platform-agnostic interfaces for microphone capture, VAD, and TTS playback.
package audio

import "context"

// Recorder captures microphone PCM frames while ctx is active.
type Recorder interface {
	Stream(ctx context.Context) (<-chan []byte, error)
}

// Player plays synthesized TTS audio bytes and stops immediately when ctx is canceled.
type Player interface {
	Play(ctx context.Context, audioBytes []byte) error
}

// VAD detects speech activity in PCM frames locally before hitting cloud STT.
type VAD interface {
	IsSpeech(pcmFrame []byte) bool
}

// SpeakerVerifier verifies whether a speech segment belongs to an enrolled speaker.
type SpeakerVerifier interface {
	Verify(ctx context.Context, pcm16 []byte) (bool, error)
}

// Transcriber converts WAV audio bytes into text via STT.
type Transcriber interface {
	Transcribe(ctx context.Context, wavAudio []byte, model string) (string, error)
}
