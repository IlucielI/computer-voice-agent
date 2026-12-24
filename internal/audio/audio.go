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
