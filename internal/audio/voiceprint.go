package audio

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

const (
	voiceprintFrameSamples = 320
	voiceprintBandCount    = 12
	voiceprintMinFreqHz    = 100.0
	voiceprintMaxFreqHz    = 7000.0
	voiceprintEnergyFloor  = 1e-4
)

// FeatureExtractor extracts a normalized voiceprint embedding from S16LE PCM audio bytes.
// External engines such as sherpa-onnx can implement this interface and plug into VoiceprintStore.
type FeatureExtractor interface {
	Extract(pcm16 []byte) ([]float64, error)
}

// AcousticFeatureExtractor is a pure-Go feature extractor using frame energy, ZCR, and spectral band energies.
type AcousticFeatureExtractor struct {
	sampleRate float64
}

// NewAcousticFeatureExtractor constructs a pure-Go AcousticFeatureExtractor for 16kHz audio.
func NewAcousticFeatureExtractor() *AcousticFeatureExtractor {
	return &AcousticFeatureExtractor{sampleRate: float64(constants.AudioSampleRate)}
}

// Extract computes an L2-normalized acoustic feature vector from raw S16LE PCM bytes.
func (e *AcousticFeatureExtractor) Extract(pcm16 []byte) ([]float64, error) {
	samples := decodePCM16(pcm16)
	if len(samples) == 0 {
		return nil, errors.New("audio: empty pcm16 input")
	}

	frames := splitPCMFrames(samples, voiceprintFrameSamples)
	active := selectActiveFrames(frames)
	feats := make([][]float64, 0, len(active))
	for _, frame := range active {
		feats = append(feats, e.extractFrame(frame))
	}

	dims := 2 + voiceprintBandCount
	vec := make([]float64, dims*2)
	for _, f := range feats {
		for i, v := range f {
			vec[i] += v
		}
	}
	count := float64(len(feats))
	for i := 0; i < dims; i++ {
		vec[i] /= count
	}
	for _, f := range feats {
		for i, v := range f {
			d := v - vec[i]
			vec[dims+i] += d * d
		}
	}
	for i := 0; i < dims; i++ {
		vec[dims+i] = math.Sqrt(vec[dims+i] / count)
	}

	norm := l2Normalize(vec)
	if norm == nil {
		return nil, errors.New("audio: silent or zero-energy pcm16 input")
	}
	return norm, nil
}

func (e *AcousticFeatureExtractor) extractFrame(frame []float64) []float64 {
	n := float64(len(frame))
	var sumSq float64
	crossings := 0
	for i, s := range frame {
		sumSq += s * s
		if i > 0 && ((frame[i-1] >= 0 && s < 0) || (frame[i-1] < 0 && s >= 0)) {
			crossings++
		}
	}

	rms := math.Sqrt(sumSq / n)
	zcr := float64(crossings) / n

	out := make([]float64, 2+voiceprintBandCount)
	out[0] = rms
	out[1] = zcr

	logMin := math.Log(voiceprintMinFreqHz)
	logMax := math.Log(voiceprintMaxFreqHz)
	for b := 0; b < voiceprintBandCount; b++ {
		frac := float64(b) / float64(voiceprintBandCount-1)
		freq := math.Exp(logMin + frac*(logMax-logMin))
		power := goertzelPower(frame, freq, e.sampleRate)
		out[2+b] = math.Log1p(power)
	}
	return out
}

func goertzelPower(frame []float64, freq, sampleRate float64) float64 {
	omega := 2.0 * math.Pi * freq / sampleRate
	coeff := 2.0 * math.Cos(omega)
	var q1, q2 float64
	for _, s := range frame {
		q0 := coeff*q1 - q2 + s
		q2 = q1
		q1 = q0
	}
	power := q1*q1 + q2*q2 - q1*q2*coeff
	if power < 0 {
		return 0
	}
	return power / float64(len(frame))
}

func decodePCM16(pcm16 []byte) []float64 {
	n := len(pcm16) / 2
	if n == 0 {
		return nil
	}
	samples := make([]float64, n)
	for i := 0; i < n; i++ {
		raw := int16(binary.LittleEndian.Uint16(pcm16[i*2 : i*2+2])) // #nosec G115 -- two's complement PCM16 sample
		samples[i] = float64(raw) / 32768.0
	}
	return samples
}

func splitPCMFrames(samples []float64, frameSize int) [][]float64 {
	if len(samples) <= frameSize {
		return [][]float64{samples}
	}
	frames := make([][]float64, 0, (len(samples)+frameSize-1)/frameSize)
	for start := 0; start < len(samples); start += frameSize {
		end := start + frameSize
		if end > len(samples) {
			end = len(samples)
		}
		frames = append(frames, samples[start:end])
	}
	return frames
}

func selectActiveFrames(frames [][]float64) [][]float64 {
	active := make([][]float64, 0, len(frames))
	for _, frame := range frames {
		if frameRMS(frame) >= voiceprintEnergyFloor {
			active = append(active, frame)
		}
	}
	if len(active) == 0 {
		return frames
	}
	return active
}

func frameRMS(frame []float64) float64 {
	if len(frame) == 0 {
		return 0
	}
	var sumSq float64
	for _, s := range frame {
		sumSq += s * s
	}
	return math.Sqrt(sumSq / float64(len(frame)))
}

func l2Normalize(vec []float64) []float64 {
	var sumSq float64
	for _, v := range vec {
		sumSq += v * v
	}
	if sumSq == 0 {
		return nil
	}
	norm := math.Sqrt(sumSq)
	out := make([]float64, len(vec))
	for i, v := range vec {
		out[i] = v / norm
	}
	return out
}

// CosineSimilarity computes cosine similarity in [-1, 1] between two equal-length vectors.
func CosineSimilarity(a, b []float64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		dot += a[i] * b[i]
		normA += a[i] * a[i]
		normB += b[i] * b[i]
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

// Voiceprint represents an enrolled speaker embedding persisted in voiceprints.json.
type Voiceprint struct {
	Name      string    `json:"name"`
	Embedding []float64 `json:"embedding"`
	Samples   int       `json:"samples"`
	UpdatedAt time.Time `json:"updated_at"`
}

type voiceprintFile struct {
	Voiceprints []Voiceprint `json:"voiceprints"`
}

// VoiceprintStore manages enrolled speaker voiceprints in a local JSON file (mode 0600).
type VoiceprintStore struct {
	mu        sync.RWMutex
	path      string
	threshold float64
	extractor FeatureExtractor
	items     map[string]Voiceprint
}

// DefaultVoiceprintsPath returns ~/.config/computer-voice-agent/voiceprints.json.
func DefaultVoiceprintsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(dir, constants.AppName, constants.DefaultVoiceprintsFile), nil
}

// NewVoiceprintStore opens or initializes a VoiceprintStore with the default pure-Go FeatureExtractor.
func NewVoiceprintStore(path string) (*VoiceprintStore, error) {
	return NewVoiceprintStoreWithExtractor(path, NewAcousticFeatureExtractor())
}

// NewVoiceprintStoreWithExtractor opens or initializes a VoiceprintStore with a custom FeatureExtractor.
func NewVoiceprintStoreWithExtractor(path string, extractor FeatureExtractor) (*VoiceprintStore, error) {
	if extractor == nil {
		extractor = NewAcousticFeatureExtractor()
	}
	resolved, err := resolveVoiceprintsPath(path)
	if err != nil {
		return nil, err
	}

	store := &VoiceprintStore{
		path:      resolved,
		threshold: constants.DefaultSpeakerThreshold,
		extractor: extractor,
		items:     make(map[string]Voiceprint),
	}
	if err := store.load(); err != nil {
		return nil, err
	}
	return store, nil
}

// SetThreshold updates the cosine similarity threshold used by Verify.
func (s *VoiceprintStore) SetThreshold(threshold float64) {
	if threshold <= 0 {
		return
	}
	s.mu.Lock()
	s.threshold = threshold
	s.mu.Unlock()
}

// Enroll extracts and averages embeddings from PCM16 samples for speaker name and persists them.
func (s *VoiceprintStore) Enroll(name string, samples [][]byte) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return errors.New("voiceprint name must not be empty")
	}
	if len(samples) == 0 {
		return errors.New("at least one audio sample is required")
	}

	var avg []float64
	for i, sample := range samples {
		vec, err := s.extractor.Extract(sample)
		if err != nil {
			return fmt.Errorf("extract sample %d: %w", i+1, err)
		}
		if avg == nil {
			avg = make([]float64, len(vec))
		}
		if len(vec) != len(avg) {
			return fmt.Errorf("inconsistent embedding dimension: got %d want %d", len(vec), len(avg))
		}
		for j, v := range vec {
			avg[j] += v
		}
	}

	centroid := l2Normalize(avg)
	if centroid == nil {
		return errors.New("failed to normalize voiceprint centroid")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[trimmed] = Voiceprint{
		Name:      trimmed,
		Embedding: centroid,
		Samples:   len(samples),
		UpdatedAt: time.Now().UTC(),
	}
	return s.saveLocked()
}

// List returns all enrolled voiceprints sorted by name.
func (s *VoiceprintStore) List() ([]Voiceprint, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]Voiceprint, 0, len(s.items))
	for _, vp := range s.items {
		cp := vp
		cp.Embedding = append([]float64(nil), vp.Embedding...)
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// Remove deletes the named voiceprint and updates the backing JSON file.
func (s *VoiceprintStore) Remove(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return errors.New("voiceprint name must not be empty")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[trimmed]; !ok {
		return fmt.Errorf("voiceprint %q not found", trimmed)
	}
	delete(s.items, trimmed)
	return s.saveLocked()
}

// Verify checks whether pcm16 matches any enrolled voiceprint above the configured threshold.
func (s *VoiceprintStore) Verify(ctx context.Context, pcm16 []byte) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	s.mu.RLock()
	if len(s.items) == 0 {
		s.mu.RUnlock()
		return false, nil
	}
	threshold := s.threshold
	enrolled := make([]Voiceprint, 0, len(s.items))
	for _, vp := range s.items {
		enrolled = append(enrolled, vp)
	}
	s.mu.RUnlock()

	probe, err := s.extractor.Extract(pcm16)
	if err != nil {
		return false, err
	}

	for _, vp := range enrolled {
		if CosineSimilarity(probe, vp.Embedding) >= threshold {
			return true, nil
		}
	}
	return false, nil
}

func (s *VoiceprintStore) load() error {
	data, err := os.ReadFile(s.path) // #nosec G304 -- resolved user voiceprints path
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read voiceprints %s: %w", s.path, err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return nil
	}

	var parsed voiceprintFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return fmt.Errorf("parse voiceprints %s: %w", s.path, err)
	}
	for _, vp := range parsed.Voiceprints {
		if vp.Name != "" && len(vp.Embedding) > 0 {
			s.items[vp.Name] = vp
		}
	}
	return nil
}

func (s *VoiceprintStore) saveLocked() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create voiceprints dir: %w", err)
	}

	list := make([]Voiceprint, 0, len(s.items))
	for _, vp := range s.items {
		list = append(list, vp)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Name < list[j].Name
	})

	payload, err := json.MarshalIndent(voiceprintFile{Voiceprints: list}, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal voiceprints: %w", err)
	}

	if err := os.WriteFile(s.path, payload, 0o600); err != nil {
		return fmt.Errorf("write voiceprints %s: %w", s.path, err)
	}
	return nil
}

func resolveVoiceprintsPath(path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return DefaultVoiceprintsPath()
	}
	if strings.HasPrefix(trimmed, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home dir: %w", err)
		}
		return filepath.Join(home, trimmed[2:]), nil
	}
	return filepath.Clean(trimmed), nil
}

// AcousticSpeakerVerifier adapts VoiceprintStore with an explicit similarity threshold.
type AcousticSpeakerVerifier struct {
	store *VoiceprintStore
}

// NewAcousticSpeakerVerifier wraps store as an audio.SpeakerVerifier with the given threshold.
func NewAcousticSpeakerVerifier(store *VoiceprintStore, threshold float64) *AcousticSpeakerVerifier {
	if store != nil && threshold > 0 {
		store.SetThreshold(threshold)
	}
	return &AcousticSpeakerVerifier{store: store}
}

// Verify delegates speaker verification to the underlying VoiceprintStore.
func (v *AcousticSpeakerVerifier) Verify(ctx context.Context, pcm16 []byte) (bool, error) {
	if v == nil || v.store == nil {
		return false, errors.New("speaker verifier store is nil")
	}
	return v.store.Verify(ctx, pcm16)
}
