package app

import (
	"net/http"

	"github.com/utsei/relay/internal/pkg/config"
	"github.com/utsei/relay/internal/pkg/hub"
	"github.com/utsei/relay/internal/pkg/server"
)

type App struct {
	config  config.Config
	hub     *hub.Hub
	mux     *http.ServeMux
	modules []Module
}

func New() *App {
	return &App{
		config: config.Load(),
		hub:    hub.New(),
		mux:    http.NewServeMux(),
	}
}

func (a *App) RegisterModule(m Module) {
	a.modules = append(a.modules, m)
}

func (a *App) Initialize() error {
	apiPrefix := "/api/" + a.config.APIVersion
	for _, m := range a.modules {
		if err := m.Initialize(a.config, a.hub); err != nil {
			return err
		}
		m.RegisterRoutes(a.mux, apiPrefix)
	}
	return nil
}

func (a *App) Start() error {
	return server.ListenAndServe(a.config.Addr(), a.mux)
}
