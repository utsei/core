package api

import (
	"encoding/json"
	"log"
	"net/http"

	"github.com/gorilla/websocket"
	"github.com/utsei/relay/internal/hub"
	"github.com/utsei/relay/internal/protocol"
)

type WSHandler struct {
	hub      *hub.Hub
	upgrader websocket.Upgrader
}

func NewWSHandler(h *hub.Hub, allowedOrigin string) *WSHandler {
	return &WSHandler{
		hub: h,
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool {
				if allowedOrigin == "*" || allowedOrigin == "" {
					return true
				}
				return r.Header.Get("Origin") == allowedOrigin
			},
		},
	}
}

func (wsh *WSHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /ws", wsh.handleWS)
}

func (wsh *WSHandler) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := wsh.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("ws upgrade failed: %v", err)
		return
	}

	wsh.hub.Register(conn)
	defer wsh.hub.Unregister(conn)

	log.Printf("stage connected (total=%d)", wsh.hub.ClientCount())

	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			break
		}

		var event protocol.Event
		if err := json.Unmarshal(msg, &event); err != nil {
			continue
		}
		if err := event.Validate(); err != nil {
			continue
		}

		if event.Type == protocol.EventState {
			_, _ = wsh.hub.Broadcast(event)
		}
	}

	log.Printf("stage disconnected (total=%d)", wsh.hub.ClientCount()-1)
}
