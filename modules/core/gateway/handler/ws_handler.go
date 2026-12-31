package handler

import (
	"encoding/json"
	"log"
	"net/http"

	"github.com/gorilla/websocket"
	"github.com/utsei/relay/internal/pkg/hub"
	"github.com/utsei/relay/modules/core/gateway/domain/entity"
	"github.com/utsei/relay/modules/core/gateway/domain/service"
	"github.com/utsei/relay/modules/core/gateway/dto/request"
)

type WSHandler struct {
	hub      *hub.Hub
	service  *service.GatewayService
	upgrader websocket.Upgrader
}

func NewWSHandler(h *hub.Hub, svc *service.GatewayService, allowedOrigin string) *WSHandler {
	return &WSHandler{
		hub:     h,
		service: svc,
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

func (h *WSHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /ws", h.Connect)
}

func (h *WSHandler) Connect(w http.ResponseWriter, r *http.Request) {
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("ws upgrade failed: %v", err)
		return
	}

	h.hub.Register(conn)
	defer func() {
		h.hub.Unregister(conn)
		log.Printf("stage disconnected (total=%d)", h.hub.ClientCount())
	}()

	log.Printf("stage connected (total=%d)", h.hub.ClientCount())

	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			break
		}

		var req request.CommandRequest
		if err := json.Unmarshal(msg, &req); err != nil {
			continue
		}

		if entity.EventType(req.Type) == entity.EventState {
			_, _ = h.service.Dispatch(req)
		}
	}
}
