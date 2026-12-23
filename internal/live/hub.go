// Package live provides an in-process pub/sub hub for thread SSE updates.
package live

import (
	"sync"
)

type Event struct {
	ReplyCount int    `json:"reply_count"`
	PostNo     int64  `json:"post_no,omitempty"`
	Type       string `json:"type,omitempty"`
}

type Hub struct {
	mu   sync.RWMutex
	subs map[string]map[chan Event]struct{}
}

func NewHub() *Hub {
	return &Hub{subs: make(map[string]map[chan Event]struct{})}
}

func (h *Hub) Subscribe(key string) (<-chan Event, func()) {
	ch := make(chan Event, 4)
	h.mu.Lock()
	if h.subs[key] == nil {
		h.subs[key] = make(map[chan Event]struct{})
	}
	h.subs[key][ch] = struct{}{}
	h.mu.Unlock()
	cancel := func() {
		h.mu.Lock()
		if m, ok := h.subs[key]; ok {
			delete(m, ch)
			if len(m) == 0 {
				delete(h.subs, key)
			}
		}
		h.mu.Unlock()
	}
	return ch, cancel
}

func (h *Hub) Publish(key string, ev Event) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.subs[key] {
		select {
		case ch <- ev:
		default: // slow subscriber: drop update, next poll/reload catches up
		}
	}
}

// Presence tracks approximate online counts per key with TTL-free peers.
type Presence struct {
	mu    sync.Mutex
	peers map[string]map[string]int64
}

func NewPresence() *Presence {
	return &Presence{peers: make(map[string]map[string]int64)}
}

func (p *Presence) Touch(peer string, now int64) {
	p.mu.Lock()
	p.peers["online"] = map[string]int64{peer: now}
	if len(p.peers["online"]) > 5000 {
		p.peers["online"] = map[string]int64{peer: now}
	}
	p.mu.Unlock()
}

func (p *Presence) Count(now int64) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, ts := range p.peers["online"] {
		if now-ts < 300 {
			n++
		}
	}
	return n
}
