package bundle

import (
	"bytes"
	"strconv"
	"strings"
	"sync"
)

// previewWidth is the live bubble stream's encoded width. The shell scales it
// to the bubble; the camera track keeps the full capture size.
const previewWidth = 640

// maxPreviewFrame caps one multipart JPEG so a corrupt header cannot make the
// parser allocate without bound.
const maxPreviewFrame = 32 * 1024 * 1024

// PreviewStream parses FFmpeg's mpjpeg stdout and fans complete JPEG frames
// out to live-preview HTTP clients. It never blocks FFmpeg: a slow viewer
// keeps only the latest queued frame.
type PreviewStream struct {
	mu          sync.Mutex
	pending     []byte
	frameLength int
	latest      []byte
	subscribers map[int]chan []byte
	nextID      int
	closed      bool
	done        chan struct{}
}

func newPreviewStream() *PreviewStream {
	return &PreviewStream{
		subscribers: make(map[int]chan []byte),
		done:        make(chan struct{}),
	}
}

// Done closes when the camera encoder exits and the stream ends.
func (p *PreviewStream) Done() <-chan struct{} {
	return p.done
}

// Write consumes the mpjpeg bytes FFmpeg writes to stdout.
func (p *PreviewStream) Write(chunk []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return len(chunk), nil
	}
	p.pending = append(p.pending, chunk...)
	for {
		if p.frameLength == 0 {
			end := bytes.Index(p.pending, []byte("\r\n\r\n"))
			if end < 0 {
				if len(p.pending) > 64*1024 {
					p.pending = p.pending[:0]
				}
				break
			}
			header := string(p.pending[:end])
			p.pending = p.pending[end+4:]
			length := previewContentLength(header)
			if length <= 0 || length > maxPreviewFrame {
				continue
			}
			p.frameLength = length
		}
		if len(p.pending) < p.frameLength {
			break
		}
		frame := append([]byte(nil), p.pending[:p.frameLength]...)
		p.pending = p.pending[p.frameLength:]
		p.frameLength = 0
		p.publishLocked(frame)
	}
	if len(p.pending) == 0 {
		p.pending = nil
	} else if cap(p.pending) > 1<<20 && len(p.pending) < cap(p.pending)/2 {
		// Drop the consumed backing array while a frame is split across writes.
		p.pending = append([]byte(nil), p.pending...)
	}
	return len(chunk), nil
}

func previewContentLength(header string) int {
	for _, line := range strings.Split(header, "\r\n") {
		name, value, ok := strings.Cut(line, ":")
		if !ok || !strings.EqualFold(strings.TrimSpace(name), "content-length") {
			continue
		}
		length, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || length <= 0 {
			return 0
		}
		return length
	}
	return 0
}

func (p *PreviewStream) publishLocked(frame []byte) {
	p.latest = frame
	for _, subscriber := range p.subscribers {
		select {
		case subscriber <- frame:
			continue
		default:
		}
		// Slow viewers get the newest frame instead of a growing backlog.
		select {
		case <-subscriber:
		default:
		}
		select {
		case subscriber <- frame:
		default:
		}
	}
}

// Subscribe returns a channel that receives each new frame, starting with
// the newest one already parsed, and a cancel callback.
func (p *PreviewStream) Subscribe() (<-chan []byte, func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	channel := make(chan []byte, 1)
	if p.closed {
		close(channel)
		return channel, func() {}
	}
	id := p.nextID
	p.nextID++
	p.subscribers[id] = channel
	if p.latest != nil {
		channel <- p.latest
	}
	cancel := func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if subscriber, ok := p.subscribers[id]; ok {
			delete(p.subscribers, id)
			close(subscriber)
		}
	}
	return channel, cancel
}

// Latest returns the newest complete JPEG frame, if one arrived.
func (p *PreviewStream) Latest() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.latest
}

// Close ends every subscription and signals Done.
func (p *PreviewStream) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	for id, subscriber := range p.subscribers {
		delete(p.subscribers, id)
		close(subscriber)
	}
	close(p.done)
}
