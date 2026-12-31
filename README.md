utsei/core is the Go API gateway for Utsei. It follows a modular monolith
layout (internal/app, internal/pkg, modules/core) and bridges AI clients
(utsei/nerve) with 3D embodiment runtimes (utsei/body).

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
  GET  /api/v1/status             Active WebSocket clients and last event
  POST /api/v1/tts                Synthesize dialogue as MP3 with Edge TTS
  POST /api/v1/commands           Broadcast expression, motion, pose, animation, look_at, or speak

WebSocket Realtime API
  GET  /ws                        Bidirectional JSON event stream for utsei/body
```

Events:
```json
{ "type": "expression", "payload": { "name": "happy", "intensity": 0.8 } }
{ "type": "motion",     "payload": { "name": "wave",  "duration": 2.0 } }
{ "type": "pose",      "payload": { "bones": { "Neck": [5, 0, 10] }, "duration": 2 } }
{ "type": "animation", "payload": { "keyframes": [{ "time": 0 }, { "time": 1, "rotation": [0, 360, 0] }] } }
{ "type": "look_at",    "payload": { "x": 0.0, "y": 1.6, "z": 1.0 } }
{ "type": "speak",      "payload": { "text": "Hello!", "emotion": "happy" } }
```

Quickstart:
```bash
cp .env.example .env
go mod tidy
make run
```

For development, install [Air](https://github.com/air-verse/air) and make
sure `air` is on your PATH. Run `make dev` to rebuild and restart Core when
Go sources change. The settings live in `air.toml`.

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

## CI and releases

[Core checks](.github/workflows/checks.yml) run formatting, vet, race-enabled
tests, and a build for pull requests to `main`.
[Core release](.github/workflows/release.yml) runs those checks again on a
push to `main`, then publishes standalone executables for Linux x86-64, Windows x86-64, macOS
Apple Silicon, and macOS Intel.

Download the executable for your platform from
[GitHub Releases](https://github.com/utsei/core/releases). On Linux and macOS,
mark it executable with `chmod +x <downloaded-filename>` before running it.

Releases use semantic version tags such as `v1.0.0`. Before merging to
`main`, bump the version in `VERSION` for a new release. Use the patch
number for fixes, the minor number for compatible features, and the major
number for breaking changes. The release workflow skips versions that are
already tagged.


## Speech audio

Core uses Edge TTS with `en-GB-SoniaNeural` by default. For a local
build or downloaded Core binary, install
[edge-tts](https://github.com/rany2/edge-tts) on the machine running Core:

```sh
uv tool install edge-tts==7.4.3
make run
```

Keep `edge-tts` on Core's PATH, or set `EDGE_TTS_BIN` to its executable path.
Set `EDGE_TTS_VOICE` to override the voice (for example
`en-US-EmmaMultilingualNeural`, `id-ID-GadisNeural`, or `en-IE-EmilyNeural`).
The Docker image includes the CLI. Speech text is sent to Edge's online
service, so Core needs internet access. If Edge fails on a full reply, Core
tries individual sentences with the same voice. Body plays recovered audio
and falls back to silent lip-sync when Edge returns no audio.
