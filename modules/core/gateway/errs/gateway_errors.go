package errs

import "errors"

var (
	ErrInvalidJSON          = errors.New("invalid JSON payload")
	ErrUnsupportedEventType = errors.New("unsupported event type")
)
