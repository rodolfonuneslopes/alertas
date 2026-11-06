# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/alertas ./cmd/server
# distroless has no shell to mkdir with: make the data dir here and copy it.
RUN mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/alertas /alertas
COPY --from=build --chown=nonroot:nonroot /out/data /data
# SQLite database for Telegram subscriptions (only used when
# TELEGRAM_BOT_TOKEN is set). Mount a volume here to keep it across restarts.
ENV DB_PATH=/data/alertas.db
USER nonroot:nonroot
EXPOSE 8888
ENTRYPOINT ["/alertas"]
