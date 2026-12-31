package hub

import (
	"encoding/json"
	"sync"

	"github.com/gorilla/websocket"
	"github.com/utsei/relay/internal/protocol"
)

type Hub struct {
	mu        sync.RWMutex
	clients   map[*websocket.Conn]struct{}
	lastEvent *protocol.Event
}

func New() *Hub {
	return &Hub{
		clients: make(map[*websocket.Conn]struct{}),
	}
}

func (h *Hub) Register(conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clients[conn] = struct{}{}
}

func (h *Hub) Unregister(conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients, conn)
	_ = conn.Close()
}

func (h *Hub) ClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

func (h *Hub) LastEvent() *protocol.Event {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.lastEvent == nil {
		return nil
	}
	copyEvent := *h.lastEvent
	return &copyEvent
}

func (h *Hub) Broadcast(event protocol.Event) (int, error) {
	data, err := json.Marshal(event)
	if err != nil {
		return 0, err
	}

	h.mu.Lock()
	copyEvent := event
	h.lastEvent = &copyEvent
	conns := make([]*websocket.Conn, 0, len(h.clients))
	for conn := range h.clients {
		conns = append(conns, conn)
	}
	h.mu.Unlock()

	delivered := 0
	for _, conn := range conns {
		if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
			h.Unregister(conn)
			continue
		}
		delivered++
	}

	return delivered, nil
}
