package service

import (
	"encoding/json"
	"time"

	"github.com/utsei/relay/internal/pkg/hub"
	"github.com/utsei/relay/modules/core/gateway/domain/entity"
	"github.com/utsei/relay/modules/core/gateway/dto/request"
	"github.com/utsei/relay/modules/core/gateway/dto/response"
	"github.com/utsei/relay/modules/core/gateway/errs"
)

type GatewayService struct {
	hub *hub.Hub
}

func NewGatewayService(h *hub.Hub) *GatewayService {
	return &GatewayService{hub: h}
}

func (s *GatewayService) Status() response.StatusResponse {
	return response.StatusResponse{
		ConnectedStages: s.hub.ClientCount(),
		LastEvent:       s.hub.LastEvent(),
	}
}

func (s *GatewayService) Dispatch(req request.CommandRequest) (response.CommandResponse, error) {
	eventType := entity.EventType(req.Type)
	if !eventType.IsValid() {
		return response.CommandResponse{}, errs.ErrUnsupportedEventType
	}

	payload := req.Payload
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}

	event := entity.Event{
		Type:      eventType,
		Payload:   payload,
		Timestamp: time.Now().UTC(),
	}

	delivered, err := s.hub.Broadcast(event)
	if err != nil {
		return response.CommandResponse{}, err
	}

	return response.CommandResponse{
		Delivered: delivered,
		Event:     event,
	}, nil
}
