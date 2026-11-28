// Package sse hosts the SSE hub, the notification bus and their adapter to the lightning
// notification ports.
package sse

import (
	"log"
	"sync"
)

// clientBuffer is the number of notifications a client may have pending before new ones are dropped.
const clientBuffer = 16

type client struct {
	sid, tab      string
	notifications chan Notification
}

// Hub delivers notifications to the SSE clients connected to this process.
type Hub struct {
	mu      sync.RWMutex
	clients map[*client]struct{}
}

func NewHub() *Hub { return &Hub{clients: make(map[*client]struct{})} }

// Register adds a client for (sid, tab); tab may be empty. It returns the channel of the
// notifications for this client and the function that removes this connection.
// The channel is never closed.
func (h *Hub) Register(sid, tab string) (<-chan Notification, func()) {
	c := &client{sid: sid, tab: tab, notifications: make(chan Notification, clientBuffer)}

	h.mu.Lock()
	defer h.mu.Unlock()
	h.clients[c] = struct{}{}

	return c.notifications, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.clients, c)
	}
}

// Deliver queues the notification for every client of its audience. It never blocks: the
// notification is dropped for a client whose buffer is full.
func (h *Hub) Deliver(n Notification) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients {
		if !n.Audience.includes(c.sid, c.tab) {
			continue
		}
		select {
		case c.notifications <- n:
		default:
			log.Printf("[WARN] SSE client too slow, notification dropped (event %q)", n.Event)
		}
	}
}
