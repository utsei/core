package main

import (
	"log"

	"github.com/utsei/relay/internal/app"
	"github.com/utsei/relay/modules/core/gateway"
	"github.com/utsei/relay/modules/core/health"
)

func main() {
	application := app.New()

	application.RegisterModule(health.NewModule())
	application.RegisterModule(gateway.NewModule())

	if err := application.Initialize(); err != nil {
		log.Fatalf("failed to initialize app: %v", err)
	}

	if err := application.Start(); err != nil {
		log.Fatalf("server error: %v", err)
	}
}
