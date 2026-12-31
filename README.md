utsei/relay is the Go API gateway for Utsei. It follows a modular monolith
layout (internal/app, internal/pkg, modules/core) and bridges AI clients
(utsei/link) with 3D embodiment runtimes (utsei/stage).

Structure:
```text
main.go
Makefile
Dockerfile
docker-compose.yml
internal/
  app/                            App lifecycle and Module interface
  pkg/                            Shared packages (config, hub, server)
modules/core/
  health/                         Health check module (GET /healthz)
  gateway/                        REST and WebSocket gateway module
    domain/entity/                Event types and entity definitions
    domain/service/               Gateway dispatch and status service
    dto/request/                  Request payloads
    dto/response/                 Response payloads
    errs/                         Domain errors
    handler/                      REST and WebSocket handlers
    module.go                     Module wiring
```

Two APIs:
```text
REST Control API (/api/v1)
  GET  /healthz                   Health check
  GET  /api/v1/status             Active WebSocket stages and last event
  POST /api/v1/commands           Broadcast expression, motion, look_at, or speak

WebSocket Realtime API
  GET  /ws                        Bidirectional JSON event stream for utsei/stage
```

Events:
```json
{ "type": "expression", "payload": { "name": "happy", "intensity": 0.8 } }
{ "type": "motion",     "payload": { "name": "wave",  "duration": 2.0 } }
{ "type": "look_at",    "payload": { "x": 0.0, "y": 1.6, "z": 1.0 } }
{ "type": "speak",      "payload": { "text": "Hello!", "emotion": "happy" } }
```

Quickstart:
```bash
cp .env.example .env
go mod tidy
make run
```

Or with Docker:
```bash
make docker-up
```

Environment:
```text
PORT             HTTP server port (default: 8080)
API_VERSION      API prefix version (default: v1)
ALLOWED_ORIGINS  Allowed WebSocket origin (default: *)
```

License: MIT
