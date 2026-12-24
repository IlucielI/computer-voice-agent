package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"sync"

	"github.com/gen2brain/malgo"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

// MalgoRecorder captures 16kHz mono S16LE PCM frames using miniaudio (malgo).
type MalgoRecorder struct {
	sampleRate uint32
	channels   uint32
	frameMs    uint32
}

// NewMalgoRecorder constructs a 16kHz mono S16LE PCM recorder with 20ms frames.
func NewMalgoRecorder() *MalgoRecorder {
	return &MalgoRecorder{
		sampleRate: constants.AudioSampleRate,
		channels:   constants.AudioChannels,
		frameMs:    constants.AudioFrameDurationMs,
	}
}

// Stream opens the default microphone device and streams PCM frames until ctx is canceled.
func (r *MalgoRecorder) Stream(ctx context.Context) (<-chan []byte, error) {
	return streamMalgoDevice(ctx, malgo.Capture, r.sampleRate, r.channels, r.frameMs)
}

func streamMalgoDevice(ctx context.Context, deviceType malgo.DeviceType, sampleRate, channels, frameMs uint32) (<-chan []byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	mctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return nil, fmt.Errorf("init malgo capture context: %w", err)
	}

	cfg := malgo.DefaultDeviceConfig(deviceType)
	cfg.Capture.Format = malgo.FormatS16
	cfg.Capture.Channels = channels
	cfg.SampleRate = sampleRate
	cfg.PeriodSizeInMilliseconds = frameMs
	cfg.Alsa.NoMMap = 1

	out := make(chan []byte, 64)
	callbacks := malgo.DeviceCallbacks{
		Data: func(_, inputSamples []byte, _ uint32) {
			if len(inputSamples) == 0 || ctx.Err() != nil {
				return
			}
			frame := make([]byte, len(inputSamples))
			copy(frame, inputSamples)
			select {
			case out <- frame:
			case <-ctx.Done():
			default:
				// Drop frame if consumer is temporarily behind to avoid blocking audio thread.
			}
		},
	}

	device, err := malgo.InitDevice(mctx.Context, cfg, callbacks)
	if err != nil {
		_ = mctx.Uninit()
		mctx.Free()
		return nil, fmt.Errorf("init malgo capture device: %w", err)
	}

	if err := device.Start(); err != nil {
		device.Uninit()
		_ = mctx.Uninit()
		mctx.Free()
		return nil, fmt.Errorf("start malgo capture device: %w", err)
	}

	go func() {
		<-ctx.Done()
		device.Uninit()
		_ = mctx.Uninit()
		mctx.Free()
		close(out)
	}()

	return out, nil
}

// MalgoPlayer plays WAV or raw S16LE PCM audio bytes and aborts immediately on ctx cancel.
type MalgoPlayer struct {
	defaultSampleRate uint32
	defaultChannels   uint32
}

// NewMalgoPlayer constructs a MalgoPlayer with 16kHz mono S16LE defaults for raw PCM.
func NewMalgoPlayer() *MalgoPlayer {
	return &MalgoPlayer{
		defaultSampleRate: constants.AudioSampleRate,
		defaultChannels:   constants.AudioChannels,
	}
}

// Play plays audioBytes (WAV container or raw S16LE PCM) and stops immediately when ctx is canceled.
func (p *MalgoPlayer) Play(ctx context.Context, audioBytes []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(audioBytes) == 0 {
		return nil
	}

	pcm, sampleRate, channels, format := parseAudioPayload(audioBytes, p.defaultSampleRate, p.defaultChannels)
	if len(pcm) == 0 {
		return nil
	}

	mctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return fmt.Errorf("init malgo playback context: %w", err)
	}
	defer func() {
		_ = mctx.Uninit()
		mctx.Free()
	}()

	cfg := malgo.DefaultDeviceConfig(malgo.Playback)
	cfg.Playback.Format = format
	cfg.Playback.Channels = channels
	cfg.SampleRate = sampleRate
	cfg.Alsa.NoMMap = 1

	var mu sync.Mutex
	offset := 0
	doneCh := make(chan struct{})
	var doneOnce sync.Once

	callbacks := malgo.DeviceCallbacks{
		Data: func(outputSamples, _ []byte, _ uint32) {
			mu.Lock()
			defer mu.Unlock()

			if offset >= len(pcm) || ctx.Err() != nil {
				clear(outputSamples)
				doneOnce.Do(func() { close(doneCh) })
				return
			}

			n := copy(outputSamples, pcm[offset:])
			if n < len(outputSamples) {
				clear(outputSamples[n:])
			}
			offset += n
			if offset >= len(pcm) {
				doneOnce.Do(func() { close(doneCh) })
			}
		},
	}

	device, err := malgo.InitDevice(mctx.Context, cfg, callbacks)
	if err != nil {
		return fmt.Errorf("init malgo playback device: %w", err)
	}
	defer device.Uninit()

	if err := device.Start(); err != nil {
		return fmt.Errorf("start malgo playback device: %w", err)
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-doneCh:
		return nil
	}
}

func parseAudioPayload(data []byte, defaultRate, defaultChannels uint32) (pcm []byte, sampleRate, channels uint32, format malgo.FormatType) {
	sampleRate = defaultRate
	channels = defaultChannels
	format = malgo.FormatS16

	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return data, sampleRate, channels, format
	}

	pos := 12
	for pos+8 <= len(data) {
		chunkID := string(data[pos : pos+4])
		chunkSize := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		pos += 8
		if chunkSize < 0 || pos+chunkSize > len(data) {
			break
		}
		if chunkID == "fmt " && chunkSize >= 16 {
			channels = uint32(binary.LittleEndian.Uint16(data[pos+2 : pos+4]))
			sampleRate = binary.LittleEndian.Uint32(data[pos+4 : pos+8])
			bits := binary.LittleEndian.Uint16(data[pos+14 : pos+16])
			if bits == 32 {
				format = malgo.FormatS32
			}
		}
		if chunkID == "data" {
			return data[pos : pos+chunkSize], sampleRate, channels, format
		}
		pos += chunkSize
		if chunkSize%2 != 0 {
			pos++
		}
	}

	return data, sampleRate, channels, format
}

// EncodePCMToWAV wraps raw PCM bytes in a standard 44-byte RIFF/WAVE header.
func EncodePCMToWAV(pcm []byte, sampleRate, channels, bitsPerSample uint32) []byte {
	dataLen := uint32(len(pcm)) // #nosec G115 -- audio segment length fits within 32-bit WAV container
	byteRate := sampleRate * channels * (bitsPerSample / 8)
	blockAlign := uint16(channels * (bitsPerSample / 8)) // #nosec G115 -- small channel/sample width

	buf := bytes.NewBuffer(make([]byte, 0, 44+len(pcm)))
	buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, 36+dataLen)
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))        // PCM
	_ = binary.Write(buf, binary.LittleEndian, uint16(channels)) // #nosec G115 -- small channel count
	_ = binary.Write(buf, binary.LittleEndian, sampleRate)
	_ = binary.Write(buf, binary.LittleEndian, byteRate)
	_ = binary.Write(buf, binary.LittleEndian, blockAlign)
	_ = binary.Write(buf, binary.LittleEndian, uint16(bitsPerSample)) // #nosec G115 -- 16/32 bits
	buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, dataLen)
	buf.Write(pcm)
	return buf.Bytes()
}
