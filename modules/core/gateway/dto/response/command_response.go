package response

import (
	"encoding/json"

	"github.com/utsei/relay/modules/core/gateway/domain/entity"
)

type StatusResponse struct {
	ConnectedStages int             `json:"connected_stages"`
	LastEvent       json.RawMessage `json:"last_event,omitempty"`
}

type CommandResponse struct {
	Delivered int          `json:"delivered"`
	Event     entity.Event `json:"event"`
}
