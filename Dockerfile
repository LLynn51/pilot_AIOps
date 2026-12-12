FROM golang:1.24.10-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/pilot ./cmd/pilot
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/e2echeck ./cmd/e2echeck
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/migrateknowledge ./cmd/migrateknowledge

FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/pilot /app/pilot
COPY --from=builder /out/e2echeck /app/e2echeck
COPY --from=builder /out/migrateknowledge /app/migrateknowledge
COPY manifest /app/manifest

EXPOSE 8080
ENTRYPOINT ["/app/pilot"]
CMD ["-config", "/app/manifest/config/config.docker.yaml"]
