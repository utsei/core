FROM debian:bookworm-slim AS builder

ARG WHISPER_TAG=v1.9.6

RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential \
    ca-certificates \
    cmake \
    git \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src
RUN git init \
    && git remote add origin https://github.com/ggml-org/whisper.cpp.git \
    && git fetch --depth 1 origin "refs/tags/${WHISPER_TAG}:refs/tags/${WHISPER_TAG}" \
    && git checkout "${WHISPER_TAG}"

RUN cmake -B build \
        -DCMAKE_BUILD_TYPE=Release \
        -DBUILD_SHARED_LIBS=OFF \
        -DGGML_NATIVE=OFF \
        -DWHISPER_BUILD_TESTS=OFF \
        -DWHISPER_BUILD_EXAMPLES=ON \
    && cmake --build build --target whisper-server -j "$(nproc)"

FROM debian:bookworm-slim AS models

ARG WHISPER_MODEL_FILE=ggml-small-q5_1.bin
ARG WHISPER_MODEL_URL=https://huggingface.co/ggerganov/whisper.cpp/resolve/main

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    curl \
    && rm -rf /var/lib/apt/lists/*

RUN mkdir -p /models \
    && curl -fsSL "${WHISPER_MODEL_URL}/${WHISPER_MODEL_FILE}" -o "/models/${WHISPER_MODEL_FILE}"

FROM debian:bookworm-slim

ARG WHISPER_MODEL_FILE=ggml-small-q5_1.bin

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    ffmpeg \
    libgomp1 \
    libstdc++6 \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --system --home /nonexistent --shell /usr/sbin/nologin whisper

COPY --from=builder /src/build/bin/whisper-server /usr/local/bin/whisper-server
COPY --from=models /models /models

ENV WHISPER_MODEL_PATH="/models/${WHISPER_MODEL_FILE}"
ENV WHISPER_LANGUAGE="auto"
ENV WHISPER_THREADS="4"

USER whisper
WORKDIR /tmp
EXPOSE 8178

CMD ["sh", "-c", "exec whisper-server --host 0.0.0.0 --port 8178 --model \"$WHISPER_MODEL_PATH\" --language \"$WHISPER_LANGUAGE\" --threads \"$WHISPER_THREADS\" --convert --tmp-dir /tmp"]
