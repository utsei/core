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
  POST /api/v1/tts                Synthesize dialogue as MP3/WAV with Kokoro or Edge TTS
  POST /api/v1/stt                Transcribe audio to text with whisper.cpp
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

Core keeps its standalone `CGO_ENABLED=0` binaries on Windows, macOS, and
Linux and integrates with
[chasedputnam/go-kokoro-tts](https://github.com/chasedputnam/go-kokoro-tts)
via its **gRPC `tts-server` sidecar** (recommended — model stays loaded in
memory) or its **`kokoro` CLI** (supports voice blending), with **Edge TTS**
as fallback.

### Expressive dialogue

Body requests segmented audio. Core detects mood changes using English and
Indonesian keywords. This does not change the synthesis language. For precise
timing, place a cue before the words it controls, even within a sentence.

```json
{"segmented":true,"text":"[scared] Who's there? [happy] Oh, it's you!"}
```

Supported cues are `[scared]`, `[happy]`, `[sad]`, `[angry]`, `[surprised]`,
`[relaxed]` and `[neutral]`. A cue lasts until another cue or the sentence
ends. After 12 clips, remaining text stays in the last clip. Body applies
Kokoro pitch and volume during playback. Edge applies them during synthesis.

### Prerequisites (for local go-kokoro-tts)

1. **`espeak-ng`** on `PATH`
   - Linux (Debian/Ubuntu): `sudo apt-get install espeak-ng`
   - Arch Linux: `sudo pacman -S espeak-ng`
   - macOS: `brew install espeak-ng`
   - Windows: install `espeak-ng` and add it to `PATH`
2. **ONNX Runtime** shared library (`.so`, `.dylib`, or `.dll`) from
   [microsoft/onnxruntime releases](https://github.com/microsoft/onnxruntime/releases)
   (or `brew install onnxruntime` on macOS).
3. **Model & voices** from
   [kokoro-tts releases](https://github.com/nazdridoy/kokoro-tts/releases/tag/v1.0.0):
   `kokoro-v0_19.onnx` and `voices/voices-v1.0.bin` (note: `go-kokoro-tts`
   requires Go 1.26.2+ to build).

### Option 1: Docker Compose (recommended — works on Linux, macOS, Windows)

Core and Kokoro have separate Compose files so you can run either one
independently or both together. `docker-compose.kokoro.yml` builds the
`tts-server` gRPC sidecar ([`docker/kokoro/main.go`](docker/kokoro/main.go)) on
top of `chasedputnam/go-kokoro-tts` (upstream only ships `cmd/kokoro`; our
wrapper exposes `proto/tts.TTSService` with voice blending and sentence
chunking), bundles `espeak-ng`, ONNX Runtime `1.25.1`, `kokoro-v0_19.onnx`, and
extracted `voices/*.bin` profiles, and exposes gRPC on `127.0.0.1:50051`.

Each Compose project manages one container, `core` or `kokoro`. The Make
targets create the shared external network `utsei` on demand. It
survives either project shutting down. If you use Compose directly, run
`make docker-network` once before starting the services.

| Container | Start | Logs | Stop and remove |
| --- | --- | --- | --- |
| `core` | `make docker-up` | `make docker-logs` | `make docker-down` |
| `kokoro` | `make kokoro-up` | `make kokoro-logs` | `make kokoro-down` |

To run both independently, run `make kokoro-up` then `make docker-up`.
Core in Docker connects to `kokoro:50051`. Set `DOCKER_KOKORO_GRPC_ADDR`
to override this address or leave it explicitly empty to disable gRPC.
For Core running on the host, use `make kokoro-up` and then
`KOKORO_GRPC_ADDR=127.0.0.1:50051 make run`.

Test it once `kokoro` logs `listening on :50051`:

```sh
curl -s -X POST http://127.0.0.1:8080/api/v1/tts \
  -H "Content-Type: application/json" \
  -d '{"text":"Hello from local Kokoro TTS."}' \
  -o /tmp/test.wav
file /tmp/test.wav
```

### Option 2: Native gRPC sidecar (`tts-server`, no Docker)

Requires Go 1.26.2+, `espeak-ng`, ONNX Runtime `1.25.x`, `kokoro-v0_19.onnx`,
and extracted voice `.bin` files from `voices-v1.0.bin`. Because upstream
`chasedputnam/go-kokoro-tts` currently only ships `cmd/kokoro`, copy
[`docker/kokoro/main.go`](docker/kokoro/main.go) into
`go-kokoro-tts/cmd/tts-server/main.go` and build:

```sh
git clone https://github.com/chasedputnam/go-kokoro-tts.git
cp docker/kokoro/main.go go-kokoro-tts/cmd/tts-server/main.go
cd go-kokoro-tts
go build -o tts-server ./cmd/tts-server

./tts-server \
  --addr :50051 \
  --lib /path/to/libonnxruntime.so \
  --model /path/to/kokoro-v0_19.onnx \
  --voice-dir /path/to/voices
  # optional: --cuda (NVIDIA GPU)
```

Then run Core pointed at the sidecar:

```sh
KOKORO_GRPC_ADDR=127.0.0.1:50051 make run
```

Core receives raw 24 kHz mono float32 PCM from `/tts.TTSService/Synthesize`,
converts it to 16-bit PCM WAV (`audio/wav`), and streams it to Body.

### Option 3: CLI binary (`kokoro`, supports voice blending)

```sh
KOKORO_BIN=/path/to/kokoro \
KOKORO_MODEL=/path/to/kokoro-v0_19.onnx \
KOKORO_LIB=/path/to/libonnxruntime.so \
KOKORO_VOICE_DIR=/path/to/voices \
KOKORO_VOICE="af_sarah:60,am_adam:40" \
make run
```

### TTS Environment Variables

| Variable | Default | Notes |
| --- | --- | --- |
| `TTS_PROVIDER` | `auto` | `auto` uses `go-kokoro-tts` when `KOKORO_GRPC_ADDR` or `KOKORO_BIN` is set (falling back to Edge if unreachable), `kokoro` requires it, `edge` forces Edge |
| `KOKORO_GRPC_ADDR` | `""` | Address of `tts-server` (e.g. `127.0.0.1:50051`, or `kokoro:50051` in Compose) |
| `KOKORO_BIN` | `""` | Path to `kokoro` CLI binary (used if `KOKORO_GRPC_ADDR` is empty) |
| `KOKORO_VOICE` | `bf_emma` | Voice profile or blend string (e.g. `af_sarah:60,am_adam:40`) |
| `KOKORO_LANG` | `""` | Auto-inferred from voice (`b*` -> `en-gb`, else `en-us`) |
| `KOKORO_SPEED` | `1.0` | Clamped to `0.5`–`2.0` |
| `KOKORO_MODEL` | `""` | CLI mode: path to `.onnx` model |
| `KOKORO_LIB` | `""` | CLI mode: path to ONNX Runtime shared lib |
| `KOKORO_VOICE_DIR` | `""` | CLI mode: path to voices directory |
| `KOKORO_VOCAB` | `""` | CLI mode: optional path to `vocab.json` |
| `EDGE_TTS_BIN` | `edge-tts` | Path to `edge-tts` executable |
| `EDGE_TTS_VOICE` | `en-GB-SoniaNeural` | Edge voice override (e.g. `en-US-EmmaMultilingualNeural`, `id-ID-GadisNeural`) |

### Fallback: Edge TTS

When neither `KOKORO_GRPC_ADDR` nor `KOKORO_BIN` is set (or unreachable in
`auto` mode), Core uses Edge TTS with `en-GB-SoniaNeural` by default. For a
local build or downloaded Core binary, install
[edge-tts](https://github.com/rany2/edge-tts) on the machine running Core:

```sh
uv tool install edge-tts==7.4.3
make run
```

The Docker image includes the CLI. Speech text is sent to Edge's online
service, so Core needs internet access. If Edge fails on a full reply, Core
tries individual sentences with the same voice. Body plays recovered audio
and falls back to silent lip-sync when no audio is returned.

## Speech-to-text (`whisper.cpp`)

Core exposes `POST /api/v1/stt` and integrates with
[ggml-org/whisper.cpp](https://github.com/ggml-org/whisper.cpp) while keeping
Core itself `CGO_ENABLED=0`.

### Option 1: Docker Compose sidecar (recommended)

Builds `whisper-server` (`v1.9.6`) with `ffmpeg` (`--convert`) and downloads
`ggml-small-q5_1.bin` (multilingual, supports Indonesian + English):

```sh
make whisper-up
```

Then run Core locally (`WHISPER_SERVER_URL=http://127.0.0.1:8178 make run`) or
in Docker (`make docker-up`, which connects to `http://whisper:8178` on the
shared `utsei` network).

Test transcription with `curl`:

```sh
# Multipart upload (WAV, MP3, OGG, WebM, M4A, FLAC)
curl -s -X POST http://127.0.0.1:8080/api/v1/stt \
  -F "file=@sample.wav" \
  -F "language=auto"

# Or raw audio body
curl -s -X POST "http://127.0.0.1:8080/api/v1/stt?language=id" \
  -H "Content-Type: audio/wav" \
  --data-binary @sample.wav
```

### Option 2: Native `whisper-server` or `whisper-cli`

Point Core at a locally built `whisper-server`:

```sh
WHISPER_SERVER_URL=http://127.0.0.1:8178 make run
```

Or use `whisper-cli` directly without a running server:

```sh
WHISPER_BIN=/path/to/whisper-cli \
WHISPER_MODEL=/path/to/ggml-small-q5_1.bin \
WHISPER_LANG=auto \
make run
```

### STT Environment Variables

| Variable | Default | Notes |
| --- | --- | --- |
| `STT_PROVIDER` | `auto` | `auto` / `whisper` uses `WHISPER_SERVER_URL` (falling back to `WHISPER_BIN` if configured), `whisper-server` or `whisper-cli` forces one |
| `WHISPER_SERVER_URL` | `""` | Base URL of `whisper-server` (e.g. `http://127.0.0.1:8178`, or `http://whisper:8178` in Compose) |
| `DOCKER_WHISPER_SERVER_URL` | `http://whisper:8178` | Used by Core inside `docker-compose.yml` |
| `WHISPER_MODEL_FILE` | `ggml-small-q5_1.bin` | GGML model downloaded by `docker/whisper/Dockerfile` |
| `WHISPER_LANG` | `auto` | Spoken language code (`auto`, `id`, `en`, etc.) |
| `WHISPER_PROMPT` | `""` | Optional initial prompt for vocabulary bias |
| `WHISPER_THREADS` | `4` | CPU threads for the `whisper-server` container |
| `WHISPER_BIN` | `""` | Path to local `whisper-cli` binary |
| `WHISPER_MODEL` | `""` | CLI mode: path to GGML `.bin` model |
