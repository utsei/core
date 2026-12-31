FROM golang:1.26-bookworm AS builder

ARG TARGETARCH
ARG KOKORO_COMMIT=597d7d0426d2663cdc682b7639fd2ebae61e9814
ARG ORT_VERSION=1.25.1

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    curl \
    git \
    && rm -rf /var/lib/apt/lists/*

RUN case "${TARGETARCH}" in \
        amd64) ORT_ARCH="x64" ;; \
        arm64) ORT_ARCH="aarch64" ;; \
        *) echo "Unsupported arch: ${TARGETARCH}" && exit 1 ;; \
    esac \
    && curl -fsSL "https://github.com/microsoft/onnxruntime/releases/download/v${ORT_VERSION}/onnxruntime-linux-${ORT_ARCH}-${ORT_VERSION}.tgz" \
        -o /tmp/ort.tgz \
    && tar -xzf /tmp/ort.tgz -C /tmp \
    && cp -a "/tmp/onnxruntime-linux-${ORT_ARCH}-${ORT_VERSION}/lib/libonnxruntime.so"* /usr/local/lib/ \
    && rm -rf /tmp/ort.tgz "/tmp/onnxruntime-linux-${ORT_ARCH}-${ORT_VERSION}" \
    && ldconfig

WORKDIR /src
RUN git init \
    && git remote add origin https://github.com/chasedputnam/go-kokoro-tts.git \
    && git fetch --depth 1 origin "${KOKORO_COMMIT}" \
    && git checkout FETCH_HEAD

COPY main.go ./cmd/tts-server/main.go
RUN CGO_ENABLED=1 go build -o /out/tts-server ./cmd/tts-server

FROM python:3.12-slim AS models

ARG KOKORO_MODEL_FILE=kokoro-v0_19.onnx
ARG KOKORO_RELEASE_URL=https://github.com/nazdridoy/kokoro-tts/releases/download/v1.0.0

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    curl \
    && rm -rf /var/lib/apt/lists/*

RUN mkdir -p /models/voices \
    && curl -fsSL "${KOKORO_RELEASE_URL}/${KOKORO_MODEL_FILE}" -o "/models/kokoro-v0_19.onnx" \
    && curl -fsSL "${KOKORO_RELEASE_URL}/voices-v1.0.bin" -o /tmp/voices.npz \
    && python3 -c "import os, zipfile; \
z = zipfile.ZipFile('/tmp/voices.npz'); \
[open(os.path.join('/models/voices', os.path.splitext(n)[0] + '.bin'), 'wb').write(z.read(n)) for n in z.namelist() if n.endswith('.npy')]; \
print('Extracted', len([n for n in z.namelist() if n.endswith('.npy')]), 'voices')" \
    && rm -f /tmp/voices.npz

FROM debian:bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    espeak-ng \
    libstdc++6 \
    && rm -rf /var/lib/apt/lists/*

COPY --from=builder /usr/local/lib/libonnxruntime.so* /usr/local/lib/
COPY --from=builder /out/tts-server /usr/local/bin/tts-server
COPY --from=models /models /models
RUN ldconfig

EXPOSE 50051
CMD ["tts-server", "--addr", ":50051", "--lib", "/usr/local/lib/libonnxruntime.so", "--model", "/models/kokoro-v0_19.onnx", "--voice-dir", "/models/voices"]
