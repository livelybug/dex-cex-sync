FROM golang:1.22-alpine AS builder

WORKDIR /app

COPY keeper/ ./

RUN go mod download && go build -o /app/keeper ./cmd/keeper

FROM alpine:3.20

RUN apk add --no-cache ca-certificates curl

WORKDIR /app

ENV CONFIG_PATH=/app/config/config.json
ENV SQLITE_PATH=/data/keeper.db

RUN mkdir -p /app/config /data

COPY --from=builder /app/keeper /app/keeper
COPY --from=builder /app/config/config.json /app/config/config.json

EXPOSE 8080

ENTRYPOINT ["/app/keeper"]
