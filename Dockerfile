FROM golang:1.23-alpine AS builder
WORKDIR /app

COPY go.mod ./
RUN go mod download

COPY . .
RUN go mod tidy && CGO_ENABLED=0 GOOS=linux go build -o /app/relay .

FROM alpine:3.21
WORKDIR /app
COPY --from=builder /app/relay /app/relay
EXPOSE 8080
CMD ["/app/relay"]
