package audio

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

func synthSinePCM16(freqHz float64, durationMs int, amp float64) []byte {
	numSamples := constants.AudioSampleRate * durationMs / 1000
	buf := make([]byte, numSamples*2)
	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(constants.AudioSampleRate)
		val := amp * math.Sin(2*math.Pi*freqHz*t)
		sample := int16(val * 32767.0)
		binary.LittleEndian.PutUint16(buf[i*2:i*2+2], uint16(sample))
	}
	return buf
}

func TestVoiceprintStore_EnrollListVerifyRemove(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "voiceprints.json")

	store, err := NewVoiceprintStore(path)
	if err != nil {
		t.Fatalf("NewVoiceprintStore: %v", err)
	}

	// Empty store rejects verification.
	ok, err := store.Verify(context.Background(), synthSinePCM16(220, 200, 0.5))
	if err != nil {
		t.Fatalf("Verify empty store: %v", err)
	}
	if ok {
		t.Fatal("expected empty store to return false")
	}

	// Enroll speaker with 220Hz-like spectral profile.
	samples := [][]byte{
		synthSinePCM16(220, 250, 0.5),
		synthSinePCM16(225, 250, 0.45),
		synthSinePCM16(218, 250, 0.55),
	}
	if err := store.Enroll("alice", samples); err != nil {
		t.Fatalf("Enroll: %v", err)
	}

	// Verify file permissions are 0600.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat voiceprints.json: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected file mode 0600, got %o", info.Mode().Perm())
	}

	// Reload from disk to verify persistence.
	reloaded, err := NewVoiceprintStore(path)
	if err != nil {
		t.Fatalf("reload NewVoiceprintStore: %v", err)
	}
	list, err := reloaded.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 || list[0].Name != "alice" || list[0].Samples != 3 {
		t.Fatalf("unexpected list: %+v", list)
	}

	verifier := NewAcousticSpeakerVerifier(reloaded, 0.80)
	matched, err := verifier.Verify(context.Background(), synthSinePCM16(221, 250, 0.5))
	if err != nil {
		t.Fatalf("Verify same speaker: %v", err)
	}
	if !matched {
		t.Fatal("expected matching speaker profile to verify true")
	}

	// Distinct high-frequency profile should be rejected at high threshold.
	other, err := verifier.Verify(context.Background(), synthSinePCM16(3500, 250, 0.5))
	if err != nil {
		t.Fatalf("Verify different speaker: %v", err)
	}
	if other {
		t.Fatal("expected distinct spectral profile to verify false")
	}

	if err := reloaded.Remove("alice"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	list, err = reloaded.List()
	if err != nil {
		t.Fatalf("List after remove: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("expected 0 voiceprints after remove, got %d", len(list))
	}
}

type stubFeatureExtractor struct {
	vec []float64
}

func (s *stubFeatureExtractor) Extract(_ []byte) ([]float64, error) {
	return append([]float64(nil), s.vec...), nil
}

func TestVoiceprintStore_PluggableExtractorAndCancel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vp.json")
	store, err := NewVoiceprintStoreWithExtractor(path, &stubFeatureExtractor{vec: []float64{1, 0, 0}})
	if err != nil {
		t.Fatalf("NewVoiceprintStoreWithExtractor: %v", err)
	}
	if err := store.Enroll("bob", [][]byte{{1, 2}}); err != nil {
		t.Fatalf("Enroll: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.Verify(ctx, []byte{1, 2}); err == nil {
		t.Fatal("expected canceled context error")
	}
}
