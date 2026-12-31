# utsei/relay

Go API gateway for **Utsei** following a modular monolith layout (`internal/app`, `internal/pkg`, `modules/core/<module>`). It bridges AI clients (via [`utsei/link`](https://github.com/utsei/link)) and 3D embodiment runtimes (via [`utsei/stage`](https://github.com/utsei/stage)).

## Architecture

```
Claude / GPT / Gemini
        │  MCP (stdio)
        ▼
   utsei/link  (TypeScript)
        │  REST Control API
        ▼
   utsei/relay (Go Gateway)
        │  WebSocket Realtime API
        ▼
   utsei/stage (Godot 4 / GDScript)
```

## Project Structure

```
.
├── main.go
├── Makefile
├── Dockerfile
├── docker-compose.yml
├── internal/
│   ├── app/                # App lifecycle & Module interface
│   └── pkg/                # Shared packages (config, hub, server)
└── modules/
    └── core/
        ├── health/         # GET /healthz
        └── gateway/        # REST + WebSocket APIs
            ├── domain/
            │   ├── entity/
            │   └── service/
            ├── dto/
            │   ├── request/
            │   └── response/
            ├── errs/
            ├── handler/
            └── module.go
```

## Two APIs

1. **REST Control API** (`/api/v1`)
   - `GET /healthz` — Health check
   - `GET /api/v1/status` — Active WebSocket clients and last event
   - `POST /api/v1/commands` — Broadcast `expression`, `motion`, `look_at`, or `speak`
2. **WebSocket Realtime API**
   - `GET /ws` — Bidirectional JSON event stream for `utsei/stage`

## Quickstart

```bash
cp .env.example .env
go mod tidy
make run
```

Or with Docker:

```bash
make docker-up
```

## Environment Variables

| Variable | Default | Description |
| --- | --- | --- |
| `PORT` | `8080` | HTTP server port |
| `API_VERSION` | `v1` | API prefix version (`/api/v{API_VERSION}`) |
| `ALLOWED_ORIGINS` | `*` | Allowed WebSocket origin |

## License

MIT
