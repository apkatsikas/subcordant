package runner

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/apkatsikas/subcordant/interfaces"
	"github.com/apkatsikas/subcordant/playlist"
	"github.com/apkatsikas/subcordant/types"
	flagutil "github.com/apkatsikas/subcordant/util/flag"
	"github.com/disgoorg/disgo/voice"
)

type quietDiscord struct{ interfaces.IDiscordClient }

func (quietDiscord) SendMessage(string)                       {}
func (quietDiscord) SetFrameProvider(voice.OpusFrameProvider) {}

// slowStopStreamer plays until cancelled, then waits for release before returning.
type slowStopStreamer struct {
	prepared chan string
	stopping chan struct{}
	release  chan struct{}
}

func (s *slowStopStreamer) PrepStreamFromStream(*url.URL) error { return nil }
func (s *slowStopStreamer) PrepStreamFromFile(path string) error {
	s.prepared <- path
	return nil
}
func (s *slowStopStreamer) Stream(ctx context.Context, _ func(voice.OpusFrameProvider)) error {
	<-ctx.Done()
	s.stopping <- struct{}{}
	<-s.release
	return nil
}

func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

func TestSkipWaitsForPreviousTrackAndKeepsQueue(t *testing.T) {
	s := &slowStopStreamer{
		prepared: make(chan string, 10),
		stopping: make(chan struct{}, 10),
		release:  make(chan struct{}),
	}
	sr := &SubcordantRunner{
		discordClient:         quietDiscord{},
		streamer:              s,
		PlaylistService:       &playlist.PlaylistService{},
		StreamFrom:            flagutil.StreamFromFile,
		IdleDisconnectTimeout: 5,
	}
	for _, name := range []string{"a", "b", "c"} {
		sr.Add(types.Track{ID: name, Path: name})
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		sr.playLooper(ctx, cancel)
	}()
	if got := receive(t, s.prepared, "track a"); got != "a" {
		t.Fatalf("expected a first, got %s", got)
	}

	skipDone := make(chan struct{})
	go func() {
		defer close(skipDone)
		sr.Skip()
	}()
	receive(t, s.stopping, "track a to be cancelled")

	select {
	case got := <-s.prepared:
		t.Errorf("track %s was prepared before the previous track stopped", got)
		s.prepared <- got
	case <-time.After(100 * time.Millisecond):
	}

	close(s.release)
	if got := receive(t, s.prepared, "track b"); got != "b" {
		t.Fatalf("expected b after skip, got %s", got)
	}
	receive(t, firstDone, "first loop to exit")

	sr.mu.Lock()
	queue := sr.GetPlaylist()
	idleTimerRunning := sr.idleDisconnectCancel != nil
	sr.mu.Unlock()
	if len(queue) != 2 || queue[0].ID != "b" {
		t.Errorf("expected queue [b c], got %v", queue)
	}
	if idleTimerRunning {
		t.Error("idle disconnect timer is running while a track is playing")
	}

	sr.Reset()
	receive(t, skipDone, "skip loop to exit")
}
