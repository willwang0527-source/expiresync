package web

import (
	"sync"
)

// LogHub broadcasts log messages to connected SSE clients.
type LogHub struct {
	mu      sync.RWMutex
	clients map[chan string]struct{}
}

// NewLogHub creates a new LogHub.
func NewLogHub() *LogHub {
	return &LogHub{clients: make(map[chan string]struct{})}
}

// Subscribe registers a new SSE client.
func (h *LogHub) Subscribe() chan string {
	ch := make(chan string, 64)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	return ch
}

// Unsubscribe removes a client.
func (h *LogHub) Unsubscribe(ch chan string) {
	h.mu.Lock()
	delete(h.clients, ch)
	close(ch)
	h.mu.Unlock()
}

// Publish sends a message to all connected clients (non-blocking).
func (h *LogHub) Publish(msg string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.clients {
		select {
		case ch <- msg:
		default:
			// drop message if client is too slow
		}
	}
}

// Write implements io.Writer so LogHub can be used as a log output destination.
func (h *LogHub) Write(p []byte) (n int, err error) {
	msg := string(p)
	if len(msg) > 0 && msg[len(msg)-1] == '\n' {
		msg = msg[:len(msg)-1]
	}
	h.Publish(msg)
	return len(p), nil
}
