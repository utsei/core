package hub

import (
	"encoding/json"
	"sync"

	"github.com/gorilla/websocket"
)

type client struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
}

type Hub struct {
	mu      sync.RWMutex
	clients map[*websocket.Conn]*client
	lastRaw json.RawMessage
}

func New() *Hub {
	return &Hub{
		clients: make(map[*websocket.Conn]*client),
	}
}

func (h *Hub) Register(conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clients[conn] = &client{conn: conn}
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

func (h *Hub) LastEvent() json.RawMessage {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if len(h.lastRaw) == 0 {
		return nil
	}
	out := make(json.RawMessage, len(h.lastRaw))
	copy(out, h.lastRaw)
	return out
}

func (h *Hub) Broadcast(payload any) (int, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}

	h.mu.Lock()
	h.lastRaw = append(json.RawMessage(nil), data...)
	targets := make([]*client, 0, len(h.clients))
	for _, c := range h.clients {
		targets = append(targets, c)
	}
	h.mu.Unlock()

	delivered := 0
	for _, c := range targets {
		c.writeMu.Lock()
		err := c.conn.WriteMessage(websocket.TextMessage, data)
		c.writeMu.Unlock()
		if err != nil {
			h.Unregister(c.conn)
			continue
		}
		delivered++
	}

	return delivered, nil
}
