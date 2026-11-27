# LearnSteer Backend (Go / Gin) image for Azure Container Apps.
# Secrets (DATABASE_URL, JWT_SECRET, GOOGLE_CLIENT_ID, etc.) are injected at
# runtime via Azure Container App secrets/env vars and are never baked in.

FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -S appgroup && adduser -S appuser -G appgroup
WORKDIR /app
COPY --from=build --chown=appuser:appgroup /out/server ./server
COPY --from=build --chown=appuser:appgroup /src/swagger.json ./swagger.json
USER appuser
ENV PORT=8080
ENV GIN_MODE=release
EXPOSE 8080
CMD ["./server"]
