package protocol

import (
	"encoding/json"
	"errors"
	"time"
)

type EventType string

const (
	EventExpression EventType = "expression"
	EventMotion     EventType = "motion"
	EventLookAt     EventType = "look_at"
	EventSpeak      EventType = "speak"
	EventState      EventType = "state"
)

type Event struct {
	Type      EventType       `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	Timestamp time.Time       `json:"timestamp"`
}

func (e *Event) Validate() error {
	switch e.Type {
	case EventExpression, EventMotion, EventLookAt, EventSpeak, EventState:
	default:
		return errors.New("unsupported event type")
	}

	if len(e.Payload) == 0 {
		e.Payload = json.RawMessage(`{}`)
	}

	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	}

	return nil
}
