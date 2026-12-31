package app

import (
	"net/http"

	"github.com/utsei/relay/internal/pkg/config"
	"github.com/utsei/relay/internal/pkg/hub"
)

// Module represents a self-contained application module.
type Module interface {
	Name() string
	Initialize(cfg config.Config, eventHub *hub.Hub) error
	RegisterRoutes(mux *http.ServeMux, apiPrefix string)
}
