FROM golang:1.22-alpine AS builder

ENV GOPROXY=https://goproxy.cn,direct
ENV CGO_ENABLED=1

RUN apk add --no-cache gcc musl-dev sqlite-dev

WORKDIR /app

COPY keeper/go.mod keeper/go.sum ./
RUN go mod download

COPY keeper/ ./
RUN go build -o /app/keeper ./cmd/keeper

FROM alpine:3.20

RUN apk add --no-cache ca-certificates curl sqlite-libs

WORKDIR /app

ENV CONFIG_PATH=/app/config/config.json
ENV SQLITE_PATH=/data/keeper.db

RUN mkdir -p /app/config /data

COPY --from=builder /app/keeper /app/keeper
# config.json is provided via volume mount at runtime
# (see deploy/docker-compose.yml)

EXPOSE 8080

ENTRYPOINT ["/app/keeper"]
