package health

import (
	"net/http"

	"github.com/utsei/core/internal/pkg/config"
	"github.com/utsei/core/internal/pkg/hub"
	"github.com/utsei/core/modules/core/health/handler"
)

type Module struct {
	handler *handler.HealthHandler
}

func NewModule() *Module {
	return &Module{}
}

func (m *Module) Name() string {
	return "health"
}

func (m *Module) Initialize(_ config.Config, _ *hub.Hub) error {
	m.handler = handler.NewHealthHandler()
	return nil
}

func (m *Module) RegisterRoutes(mux *http.ServeMux, _ string) {
	m.handler.RegisterRoutes(mux)
}
