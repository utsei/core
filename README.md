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
  pkg/                            Shared packages (ai, config, hub, server)
worker/
  cloudflared-llama.js            Optional Cloudflare Worker proxy for Workers AI (chat)
modules/core/
  health/                         Health check module (GET /healthz)
  gateway/                        REST and WebSocket gateway module
    domain/entity/                Event types and entity definitions
    domain/service/               Gateway dispatch and status service
    dto/request/                  Request payloads
    dto/response/                 Response payloads
    errs/                         Domain errors
    handler/                      REST, WebSocket, TTS, STT, and AI chat handlers
    module.go                     Module wiring
```

Two APIs:
```text
REST Control API (/api/v1)
  GET  /healthz                   Health check
  GET  /api/v1/status             Active WebSocket clients and last event
  POST /api/v1/tts                Synthesize dialogue as MP3/WAV with Kokoro or Edge TTS
  POST /api/v1/stt                Transcribe audio to text with Sherpa-ONNX (Zipformer)
  POST /api/v1/chat               Chat with Cloudflare Workers AI (optionally broadcast speak to Body)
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

Body requests segmented Kokoro audio with `kokoro_only: true`. When Kokoro
is unavailable, these requests fail instead of falling back to Edge.
Core detects mood changes using English keywords. This does not change the
synthesis language. For precise
timing, place a cue before the words it controls, even within a sentence.

```json
{"segmented":true,"kokoro_only":true,"text":"[scared] Who's there? [happy] Oh, it's you!"}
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
| `TTS_PROVIDER` | `auto` | Default for requests without `kokoro_only`. `auto` uses Kokoro when configured and falls back to Edge if unreachable. `kokoro` requires Kokoro. `edge` selects Edge. |
| `KOKORO_CPUS` | `2.0` | Compose CPU quota for this sidecar in logical CPUs. Lower it to reduce peak load at the cost of slower responses. |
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
| `EDGE_TTS_VOICE` | `en-GB-SoniaNeural` | Edge voice override (e.g. `en-US-EmmaMultilingualNeural`, `en-US-JennyNeural`) |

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

## Speech-to-text (Sherpa-ONNX Zipformer)

Core exposes `POST /api/v1/stt` and integrates with
[k2-fsa/sherpa-onnx](https://github.com/k2-fsa/sherpa-onnx) using a lightweight
Zipformer ONNX transducer sidecar (`int8` quantized) while keeping Core itself
`CGO_ENABLED=0`.

### Docker Compose sidecar

Builds the `sherpa` sidecar with `sherpa-onnx`, `ffmpeg`, and
`sherpa-onnx-zipformer-gigaspeech-2023-12-12`:

```sh
make sherpa-up
```

Then run Core locally (`SHERPA_SERVER_URL=http://127.0.0.1:8178 make run`) or
in Docker (`make docker-up`, which connects to `http://sherpa:8178` on the
shared `utsei` network).

Test transcription with `curl`:

```sh
# Multipart upload (WAV, MP3, OGG, WebM, M4A, FLAC)
curl -s -X POST http://127.0.0.1:8080/api/v1/stt \
  -F "file=@sample.wav"

# Or raw audio body
curl -s -X POST http://127.0.0.1:8080/api/v1/stt \
  -H "Content-Type: audio/wav" \
  --data-binary @sample.wav
```

### STT Environment Variables

| Variable | Default | Notes |
| --- | --- | --- |
| `STT_PROVIDER` | `sherpa` | Speech-to-text provider (`sherpa`) |
| `SHERPA_SERVER_URL` | `""` | Base URL for the Sherpa-ONNX HTTP sidecar (e.g. `http://127.0.0.1:8178`; Compose sets `http://sherpa:8178` automatically) |
| `SHERPA_MODEL_NAME` | `sherpa-onnx-zipformer-gigaspeech-2023-12-12` | Pretrained Zipformer model archive from `k2-fsa/sherpa-onnx` `asr-models` releases |
| `SHERPA_LANG` | `en` | Language label reported for transcriptions |
| `SHERPA_CPUS` | `2.0` | Compose CPU quota for this sidecar in logical CPUs. Lower it to reduce peak load at the cost of slower responses. |
| `SHERPA_THREADS` | `2` | CPU threads for the `sherpa` sidecar container |

## Cloudflare Workers AI (`POST /api/v1/chat`)

Core includes a built-in Cloudflare Worker AI client (`internal/pkg/ai`) backed by [`worker/cloudflared-llama.js`](worker/cloudflared-llama.js).

Deploy [`worker/cloudflared-llama.js`](worker/cloudflared-llama.js) with an `AI` binding and secret `AI_WORKER_KEY`, then set `AI_ENDPOINT` and `AI_WORKER_KEY`:

```sh
AI_ENDPOINT=https://your-worker.workers.dev \
AI_WORKER_KEY=your-worker-secret \
make run
```

### Example Request

```sh
curl -s -X POST http://127.0.0.1:8080/api/v1/chat \
  -H "Content-Type: application/json" \
  -d '{"message":"Hello Utsei!","speak":true}'
```

When `"speak": true` is passed, Core also broadcasts a `speak` event containing the AI reply to all connected `utsei/body` WebSocket stages.

### AI Environment Variables

| Variable | Default | Notes |
| --- | --- | --- |
| `AI_ENDPOINT` | `""` | Cloudflare Worker URL for `POST /api/v1/chat` |
| `AI_WORKER_KEY` | `""` | Shared secret sent in `x-token` header |
| `AI_MODEL` | `@cf/meta/llama-3.2-11b-vision-instruct` | Default LLM model passed to the Worker |
| `AI_TIMEOUT_SECONDS` | `120` | Request timeout in seconds |
| `AI_SYSTEM_PROMPT` | built-in Utsei prompt | Optional default system prompt for `POST /api/v1/chat` |

## Personal memory

Set `MEMORY_ENABLED=true` in Core's `.env` to enable memory on a Core instance
you use privately. Core shares one memory store with every client connected
to that instance. The memory endpoint uses the same access controls as the
rest of the Core API.

In voice chat, Core recognizes short statements such as `Namaku Rafi`,
`Warna favoritku biru`, and `I like jazz`. It stores the fact locally. When
a later question mentions the topic, such as `Rekomendasi warna untuk kamar?`,
Core sends up to three relevant facts with the AI request. Replies and chat
transcripts are excluded from the memory file. Matching uses the words in
the latest message and recognizes questions about your name.

The file defaults to `data/memory.json` relative to Core's working directory.
Set `MEMORY_FILE` to use a different path. Docker Compose persists
`/app/data` in the `core-data` volume. The store holds up to 64 facts and keeps
them across restarts. Nerve can search, save, or forget facts through
`POST /api/v1/memory` using the same store.
