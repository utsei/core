FROM golang:1.23-alpine AS builder
WORKDIR /app

COPY go.mod ./
RUN go mod download

COPY . .
RUN go mod tidy && CGO_ENABLED=0 GOOS=linux go build -o /app/core .

FROM alpine:3.21
RUN apk add --no-cache python3 py3-pip ca-certificates \
    && python3 -m venv /opt/edge-tts \
    && /opt/edge-tts/bin/pip install --no-cache-dir edge-tts==7.4.3
ENV EDGE_TTS_BIN=/opt/edge-tts/bin/edge-tts
WORKDIR /app
COPY --from=builder /app/core /app/core
EXPOSE 8080
CMD ["/app/core"]
