package streamer

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/disgoorg/disgo/voice"
)

type trackedPipe struct {
	*io.PipeReader
	closed chan struct{}
}

func newTrackedPipe() *trackedPipe {
	r, _ := io.Pipe()
	return &trackedPipe{PipeReader: r, closed: make(chan struct{}, 10)}
}

func (p *trackedPipe) Close() error {
	p.closed <- struct{}{}
	return p.PipeReader.Close()
}

// A skipped stream must clean up its own ffmpeg output, even if the next
// track has already been prepared on the same Streamer.
func TestCancelledStreamOnlyClosesItsOwnOutput(t *testing.T) {
	oldOut, newOut := newTrackedPipe(), newTrackedPipe()
	s := &Streamer{stdout: oldOut}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	err := s.Stream(ctx, func(voice.OpusFrameProvider) {
		s.stdout = newOut // the next track is prepared
		cancel()          // the current track is skipped
	})
	if err != nil {
		t.Fatalf("expected no error from a skipped stream, got %v", err)
	}

	select {
	case <-newOut.closed:
		t.Fatal("skipped stream closed the next track's output")
	case <-oldOut.closed:
	case <-time.After(time.Second):
		t.Fatal("skipped stream did not close its own output")
	}
}
