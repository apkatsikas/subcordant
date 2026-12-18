package streamer

import (
	"io"
	"log"
	"sync/atomic"
)

type opusFrameQueue struct {
	frames   chan []byte
	closed   chan struct{}
	provided atomic.Int64
	written  atomic.Int64
}

func newOpusFrameQueue(buffer int) *opusFrameQueue {
	return &opusFrameQueue{
		frames: make(chan []byte, buffer),
		closed: make(chan struct{}),
	}
}

func (ofq *opusFrameQueue) ProvideOpusFrame() ([]byte, error) {
	select {
	case frame, ok := <-ofq.frames:
		if !ok {
			return nil, io.EOF
		}
		n := ofq.provided.Add(1)
		if n == 1 || n%500 == 0 {
			log.Printf("[DEBUG] ProvideOpusFrame: frame %d, len=%d", n, len(frame))
		}
		return frame, nil
	case <-ofq.closed:
		return nil, io.EOF
	}
}

func (ofq *opusFrameQueue) Close() {
	select {
	case <-ofq.closed:
		// already closed
		return
	default:
		close(ofq.closed)
	}

	// Drain buffered frames so the sender hits EOF immediately.
	for len(ofq.frames) > 0 {
		<-ofq.frames
	}
}

func (ofq *opusFrameQueue) Write(p []byte) (int, error) {
	frame := make([]byte, len(p))
	copy(frame, p)

	n := ofq.written.Add(1)
	if n == 1 || n%500 == 0 {
		log.Printf("[DEBUG] Write: frame %d, len=%d", n, len(frame))
	}

	select {
	case ofq.frames <- frame:
		return len(p), nil
	case <-ofq.closed:
		return 0, io.EOF
	}
}
