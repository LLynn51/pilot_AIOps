FROM golang:1.24.10-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/pilot ./cmd/pilot

FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/pilot /app/pilot
COPY manifest /app/manifest

EXPOSE 8080
ENTRYPOINT ["/app/pilot"]
CMD ["-config", "/app/manifest/config/config.docker.yaml"]
