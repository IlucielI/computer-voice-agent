package audio

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSplitSentences(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{name: "empty", in: "   \n\t ", want: nil},
		{name: "single without punctuation", in: "Hello world", want: []string{"Hello world"}},
		{
			name: "multiple sentences",
			in:   "First sentence. Second sentence! Third question? Fourth line\nFifth...",
			want: []string{"First sentence.", "Second sentence!", "Third question?", "Fourth line", "Fifth..."},
		},
		{
			name: "preserves version numbers without space",
			in:   "Updated to v1.2 successfully. Ready now!",
			want: []string{"Updated to v1.2 successfully.", "Ready now!"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := SplitSentences(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("SplitSentences(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
}

func TestSpeakStreamed_PipeliningAndOrder(t *testing.T) {
	var mu sync.Mutex
	var played []string

	playingFirst := make(chan struct{})
	synthSecond := make(chan struct{})
	var secondStartedDuringFirstPlay atomic.Bool

	synthesize := func(_ context.Context, sentence string) ([]byte, error) {
		if sentence == "Two." {
			select {
			case <-playingFirst:
				secondStartedDuringFirstPlay.Store(true)
			default:
			}
			close(synthSecond)
		}
		return []byte(sentence), nil
	}

	play := func(_ context.Context, audioBytes []byte) error {
		s := string(audioBytes)
		if s == "One." {
			close(playingFirst)
			select {
			case <-synthSecond:
			case <-time.After(time.Second):
				return errors.New("timed out waiting for pipelined synthesis of sentence 2")
			}
		}
		mu.Lock()
		played = append(played, s)
		mu.Unlock()
		return nil
	}

	if err := SpeakStreamed(context.Background(), "One. Two. Three!", synthesize, play); err != nil {
		t.Fatalf("SpeakStreamed: %v", err)
	}

	if !secondStartedDuringFirstPlay.Load() {
		t.Fatal("expected sentence 2 synthesis to run concurrently while sentence 1 played")
	}

	want := []string{"One.", "Two.", "Three!"}
	if !reflect.DeepEqual(played, want) {
		t.Fatalf("played = %#v, want %#v", played, want)
	}
}

func TestSpeakStreamed_CancelStopsImmediately(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var playCount atomic.Int32

	synthesize := func(_ context.Context, sentence string) ([]byte, error) {
		return []byte(sentence), nil
	}
	play := func(playCtx context.Context, _ []byte) error {
		playCount.Add(1)
		cancel()
		<-playCtx.Done()
		return playCtx.Err()
	}

	err := SpeakStreamed(ctx, "First. Second. Third.", synthesize, play)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if playCount.Load() != 1 {
		t.Fatalf("expected playback to stop after 1st sentence, got %d", playCount.Load())
	}
}

func TestNewMalgoLoopbackRecorder(t *testing.T) {
	var rec Recorder = NewMalgoLoopbackRecorder()
	if rec == nil {
		t.Fatal("expected non-nil loopback recorder")
	}
}
