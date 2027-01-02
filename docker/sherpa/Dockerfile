FROM python:3.11-slim AS models

ARG SHERPA_MODEL_NAME=sherpa-onnx-zipformer-gigaspeech-2023-12-12
ARG SHERPA_MODEL_URL=https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models

RUN apt-get update && apt-get install -y --no-install-recommends \
    bzip2 \
    ca-certificates \
    curl \
    && rm -rf /var/lib/apt/lists/*

RUN mkdir -p /models \
    && curl -fsSL "${SHERPA_MODEL_URL}/${SHERPA_MODEL_NAME}.tar.bz2" \
        | tar -xjf - -C /models --strip-components=1 \
    && rm -rf /models/test_wavs \
    && for prefix in encoder decoder joiner; do \
        if ls /models/${prefix}*.int8.onnx >/dev/null 2>&1; then \
            find /models -maxdepth 1 -name "${prefix}*.onnx" ! -name "*.int8.onnx" -delete; \
        fi; \
    done

FROM python:3.11-slim

ARG SHERPA_MODEL_NAME=sherpa-onnx-zipformer-gigaspeech-2023-12-12

RUN apt-get update && apt-get install -y --no-install-recommends \
    ffmpeg \
    && rm -rf /var/lib/apt/lists/* \
    && pip install --no-cache-dir sherpa-onnx numpy \
    && useradd --system --home /nonexistent --shell /usr/sbin/nologin sherpa

COPY --from=models /models /models
COPY server.py /usr/local/bin/sherpa-server

ENV SHERPA_MODEL_DIR="/models"
ENV SHERPA_MODEL_NAME="${SHERPA_MODEL_NAME}"
ENV SHERPA_LANGUAGE="en"
ENV SHERPA_THREADS="2"
ENV SHERPA_HOST="0.0.0.0"
ENV SHERPA_PORT="8178"

USER sherpa
WORKDIR /tmp
EXPOSE 8178

CMD ["python3", "/usr/local/bin/sherpa-server"]
