# utsei/relay

Go API gateway for **Utsei**. It bridges AI clients (via [`utsei/link`](https://github.com/utsei/link)) and 3D embodiment runtimes (via [`utsei/stage`](https://github.com/utsei/stage)).

## Architecture

```
Claude / GPT / Gemini
        │  MCP
        ▼
   utsei/link  (TypeScript)
        │  REST Control API
        ▼
   utsei/relay (Go Gateway)
        │  WebSocket Realtime API
        ▼
   utsei/stage (Godot 4 / GDScript)
```

## Two APIs

1. **REST Control API** — Used by MCP servers (`utsei/link`), scripts, or external services to inspect state and send character commands.
   - `GET /healthz` — Health check
   - `GET /api/v1/status` — Active WebSocket clients and last event
   - `POST /api/v1/commands` — Broadcast a command (`expression`, `motion`, `look_at`, `speak`) to connected stages

2. **WebSocket Realtime API** — Used by 3D clients (`utsei/stage`) to receive commands in real time and optionally report state updates back.
   - `GET /ws` — Bidirectional JSON event stream

### Command Envelope

```json
{
  "type": "expression",
  "payload": {
    "name": "happy",
    "intensity": 0.8
  },
  "timestamp": "2026-12-31T00:00:00Z"
}
```

Supported `type` values: `expression`, `motion`, `look_at`, `speak`, `state`.

## Quickstart

```bash
cp .env.example .env
go mod tidy
go run ./cmd/relay
```

Test sending a command:

```bash
curl -X POST http://localhost:8080/api/v1/commands \
  -H "Content-Type: application/json" \
  -d '{"type":"expression","payload":{"name":"happy","intensity":0.8}}'
```

## Environment Variables

| Variable | Default | Description |
| --- | --- | --- |
| `RELAY_ADDR` | `:8080` | HTTP server listen address |
| `RELAY_ALLOWED_ORIGINS` | `*` | Allowed WebSocket origin check |

## License

MIT
