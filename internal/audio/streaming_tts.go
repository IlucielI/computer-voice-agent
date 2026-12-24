package audio

import (
	"context"
	"errors"
	"strings"
	"unicode"
)

type synthResult struct {
	audio []byte
	err   error
}

// SplitSentences splits text into trimmed, non-empty sentence chunks at punctuation or newline boundaries.
func SplitSentences(text string) []string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}

	runes := []rune(trimmed)
	var sentences []string
	start := 0

	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\n' {
			if chunk := strings.TrimSpace(string(runes[start:i])); chunk != "" {
				sentences = append(sentences, chunk)
			}
			start = i + 1
			continue
		}
		if !isSentenceTerminal(r) {
			continue
		}
		// Consume consecutive terminal punctuation (e.g. "..." or "?!").
		for i+1 < len(runes) && isSentenceTerminal(runes[i+1]) {
			i++
		}
		if i+1 < len(runes) && !unicode.IsSpace(runes[i+1]) {
			continue
		}
		if chunk := strings.TrimSpace(string(runes[start : i+1])); chunk != "" {
			sentences = append(sentences, chunk)
		}
		start = i + 1
	}

	if start < len(runes) {
		if chunk := strings.TrimSpace(string(runes[start:])); chunk != "" {
			sentences = append(sentences, chunk)
		}
	}
	return sentences
}

func isSentenceTerminal(r rune) bool {
	return r == '.' || r == '!' || r == '?'
}

// SpeakStreamed pipelines sentence-level TTS synthesis and playback:
// while sentence i plays, sentence i+1 is synthesized concurrently.
// It aborts immediately when ctx is canceled.
func SpeakStreamed(
	ctx context.Context,
	text string,
	synthesize func(context.Context, string) ([]byte, error),
	play func(context.Context, []byte) error,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if synthesize == nil {
		return errors.New("audio: synthesize function must not be nil")
	}
	if play == nil {
		return errors.New("audio: play function must not be nil")
	}

	sentences := SplitSentences(text)
	if len(sentences) == 0 {
		return nil
	}

	pipeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	currCh := startSynth(pipeCtx, sentences[0], synthesize)
	for i := 0; i < len(sentences); i++ {
		var res synthResult
		select {
		case <-pipeCtx.Done():
			return pipeCtx.Err()
		case res = <-currCh:
		}
		if res.err != nil {
			return res.err
		}

		var nextCh <-chan synthResult
		if i+1 < len(sentences) {
			nextCh = startSynth(pipeCtx, sentences[i+1], synthesize)
		}

		if len(res.audio) > 0 {
			if err := play(pipeCtx, res.audio); err != nil {
				return err
			}
		}
		currCh = nextCh
	}

	return nil
}

func startSynth(
	ctx context.Context,
	sentence string,
	synthesize func(context.Context, string) ([]byte, error),
) <-chan synthResult {
	ch := make(chan synthResult, 1)
	go func() {
		audioBytes, err := synthesize(ctx, sentence)
		ch <- synthResult{audio: audioBytes, err: err}
	}()
	return ch
}
