# --- сборка ---
FROM golang:1.23-alpine AS build
WORKDIR /src

COPY . .
# go mod tidy создаёт go.sum, если его ещё нет (Go на компьютере не установлен)
RUN go mod tidy && \
    go vet ./... && \
    go test ./... && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/zybi ./cmd/server

# --- запуск ---
FROM alpine:3.20
RUN adduser -D -H -u 10001 app
COPY --from=build /out/zybi /usr/local/bin/zybi
USER app
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s \
  CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/zybi"]
