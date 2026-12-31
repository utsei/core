package entity

import (
	"encoding/json"
	"time"
)

type EventType string

const (
	EventExpression EventType = "expression"
	EventMotion     EventType = "motion"
	EventPose       EventType = "pose"
	EventAnimation  EventType = "animation"
	EventLookAt     EventType = "look_at"
	EventSpeak      EventType = "speak"
	EventState      EventType = "state"
)

type Event struct {
	Type      EventType       `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	Timestamp time.Time       `json:"timestamp"`
}

func (e EventType) IsValid() bool {
	switch e {
	case EventExpression, EventMotion, EventPose, EventAnimation, EventLookAt, EventSpeak, EventState:
		return true
	default:
		return false
	}
}
