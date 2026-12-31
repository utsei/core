package gateway

import (
	"net/http"

	"github.com/utsei/relay/internal/pkg/config"
	"github.com/utsei/relay/internal/pkg/hub"
	"github.com/utsei/relay/modules/core/gateway/domain/service"
	"github.com/utsei/relay/modules/core/gateway/handler"
)

type Module struct {
	rest *handler.RESTHandler
	ws   *handler.WSHandler
}

func NewModule() *Module {
	return &Module{}
}

func (m *Module) Name() string {
	return "gateway"
}

func (m *Module) Initialize(cfg config.Config, eventHub *hub.Hub) error {
	svc := service.NewGatewayService(eventHub)
	m.rest = handler.NewRESTHandler(svc)
	m.ws = handler.NewWSHandler(eventHub, svc, cfg.AllowedOrigins)
	return nil
}

func (m *Module) RegisterRoutes(mux *http.ServeMux, apiPrefix string) {
	m.rest.RegisterRoutes(mux, apiPrefix)
	m.ws.RegisterRoutes(mux)
}
