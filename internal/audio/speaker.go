package audio

import "context"

// NoopSpeakerVerifier is the MVP pass-through SpeakerVerifier that accepts all speech segments.
type NoopSpeakerVerifier struct{}

// NewNoopSpeakerVerifier constructs a NoopSpeakerVerifier.
func NewNoopSpeakerVerifier() *NoopSpeakerVerifier {
	return &NoopSpeakerVerifier{}
}

// Verify always returns true, nil as the MVP pass-through hook.
func (v *NoopSpeakerVerifier) Verify(_ context.Context, _ []byte) (bool, error) {
	return true, nil
}
