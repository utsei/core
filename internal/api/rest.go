package api

import (
	"encoding/json"
	"net/http"

	"github.com/utsei/relay/internal/hub"
	"github.com/utsei/relay/internal/protocol"
)

type RESTHandler struct {
	hub *hub.Hub
}

func NewRESTHandler(h *hub.Hub) *RESTHandler {
	return &RESTHandler{hub: h}
}

func (r *RESTHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", r.handleHealth)
	mux.HandleFunc("GET /api/v1/status", r.handleStatus)
	mux.HandleFunc("POST /api/v1/commands", r.handleCommand)
}

func (r *RESTHandler) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (r *RESTHandler) handleStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"connected_stages": r.hub.ClientCount(),
		"last_event":       r.hub.LastEvent(),
	})
}

func (r *RESTHandler) handleCommand(w http.ResponseWriter, req *http.Request) {
	var event protocol.Event
	if err := json.NewDecoder(req.Body).Decode(&event); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON payload"})
		return
	}

	if err := event.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	delivered, err := r.hub.Broadcast(event)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to broadcast event"})
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]any{
		"delivered": delivered,
		"event":     event,
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
