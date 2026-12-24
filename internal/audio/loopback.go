package audio

import (
	"context"

	"github.com/gen2brain/malgo"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

// MalgoLoopbackRecorder captures system output audio (loopback/monitor) as 16kHz mono S16LE PCM frames.
type MalgoLoopbackRecorder struct {
	sampleRate uint32
	channels   uint32
	frameMs    uint32
}

// NewMalgoLoopbackRecorder constructs a loopback Recorder wrapping malgo.Loopback for meeting/system audio capture.
func NewMalgoLoopbackRecorder() *MalgoLoopbackRecorder {
	return &MalgoLoopbackRecorder{
		sampleRate: constants.AudioSampleRate,
		channels:   constants.AudioChannels,
		frameMs:    constants.AudioFrameDurationMs,
	}
}

// Stream opens the system loopback audio device and streams PCM frames until ctx is canceled.
func (r *MalgoLoopbackRecorder) Stream(ctx context.Context) (<-chan []byte, error) {
	return streamMalgoDevice(ctx, malgo.Loopback, r.sampleRate, r.channels, r.frameMs)
}
