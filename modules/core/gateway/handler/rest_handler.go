package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/utsei/relay/modules/core/gateway/domain/service"
	"github.com/utsei/relay/modules/core/gateway/dto/request"
	"github.com/utsei/relay/modules/core/gateway/errs"
)

type RESTHandler struct {
	service *service.GatewayService
}

func NewRESTHandler(svc *service.GatewayService) *RESTHandler {
	return &RESTHandler{service: svc}
}

func (h *RESTHandler) RegisterRoutes(mux *http.ServeMux, apiPrefix string) {
	mux.HandleFunc("GET "+apiPrefix+"/status", h.GetStatus)
	mux.HandleFunc("POST "+apiPrefix+"/commands", h.SendCommand)
}

func (h *RESTHandler) GetStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.service.Status())
}

func (h *RESTHandler) SendCommand(w http.ResponseWriter, r *http.Request) {
	var req request.CommandRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errs.ErrInvalidJSON.Error()})
		return
	}

	res, err := h.service.Dispatch(req)
	if err != nil {
		if errors.Is(err, errs.ErrUnsupportedEventType) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to broadcast event"})
		return
	}

	writeJSON(w, http.StatusAccepted, res)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
