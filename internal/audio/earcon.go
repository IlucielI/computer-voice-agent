package audio

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

type chimeNote struct {
	freqHz     float64
	durationMs int
}

// SynthesizeChimeWAV synthesizes a pure-Go 16kHz mono 16-bit WAV earcon for 0ms local feedback.
func SynthesizeChimeWAV(kind constants.EarconKind) ([]byte, error) {
	notes, err := chimeNotesForKind(kind)
	if err != nil {
		return nil, err
	}

	const sampleRate = constants.AudioSampleRate
	const amplitude = 0.25 * math.MaxInt16

	var pcm []byte
	for _, note := range notes {
		totalSamples := (sampleRate * note.durationMs) / 1000
		fadeSamples := totalSamples / 6
		if fadeSamples < 1 {
			fadeSamples = 1
		}

		for i := 0; i < totalSamples; i++ {
			t := float64(i) / float64(sampleRate)
			env := 1.0
			if i < fadeSamples {
				env = float64(i) / float64(fadeSamples)
			} else if i > totalSamples-fadeSamples {
				env = float64(totalSamples-i) / float64(fadeSamples)
			}
			sample := int16(amplitude * env * math.Sin(2*math.Pi*note.freqHz*t))
			var b [2]byte
			binary.LittleEndian.PutUint16(b[:], uint16(sample)) // #nosec G115 -- signed-to-unsigned 16-bit PCM bitcast
			pcm = append(pcm, b[:]...)
		}
	}

	return EncodePCMToWAV(pcm, sampleRate, constants.AudioChannels, constants.AudioBitsPerSample), nil
}

func chimeNotesForKind(kind constants.EarconKind) ([]chimeNote, error) {
	switch kind {
	case constants.EarconListening:
		return []chimeNote{
			{freqHz: 523.25, durationMs: 75},
			{freqHz: 659.25, durationMs: 95},
		}, nil
	case constants.EarconAck:
		return []chimeNote{
			{freqHz: 587.33, durationMs: 65},
			{freqHz: 880.00, durationMs: 85},
		}, nil
	case constants.EarconError:
		return []chimeNote{
			{freqHz: 440.00, durationMs: 95},
			{freqHz: 329.63, durationMs: 120},
		}, nil
	default:
		return nil, fmt.Errorf("unknown earcon kind: %s", kind)
	}
}

// AckCache stores and retrieves synthesized TTS acknowledgement audio on disk.
type AckCache struct {
	dir string
}

// DefaultAckCacheDir returns ~/.cache/computer-voice-agent/tts/.
func DefaultAckCacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("resolve user cache dir: %w", err)
	}
	return filepath.Join(base, constants.AppName, constants.DefaultTTSCacheDir), nil
}

// NewAckCache constructs an AckCache rooted at dir.
func NewAckCache(dir string) *AckCache {
	return &AckCache{dir: dir}
}

// Dir returns the cache directory path.
func (c *AckCache) Dir() string {
	return c.dir
}

// Get returns cached audio bytes for the given TTS parameters if present on disk.
func (c *AckCache) Get(model, voice, format, phrase string) ([]byte, bool, error) {
	if c.dir == "" {
		return nil, false, nil
	}
	path := c.entryPath(model, voice, format, phrase)
	data, err := os.ReadFile(path) // #nosec G304 -- filename is a SHA-256 hex digest under c.dir
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read tts cache %s: %w", path, err)
	}
	return data, true, nil
}

// Put persists TTS audio bytes to the disk cache.
func (c *AckCache) Put(model, voice, format, phrase string, data []byte) error {
	if c.dir == "" {
		return fmt.Errorf("ack cache directory is empty")
	}
	if err := os.MkdirAll(c.dir, 0o750); err != nil {
		return fmt.Errorf("create tts cache dir %s: %w", c.dir, err)
	}
	path := c.entryPath(model, voice, format, phrase)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write tts cache %s: %w", path, err)
	}
	return nil
}

func (c *AckCache) entryPath(model, voice, format, phrase string) string {
	ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(format)), ".")
	if ext == "" {
		ext = constants.DefaultTTSFormat
	}
	sum := sha256.Sum256([]byte(model + "|" + voice + "|" + ext + "|" + phrase))
	return filepath.Join(c.dir, hex.EncodeToString(sum[:])+"."+ext)
}
