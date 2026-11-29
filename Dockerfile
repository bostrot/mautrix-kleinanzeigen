FROM golang:1.26-alpine AS builder

WORKDIR /app

# sqlite3 requires CGO; goolm is pure-Go so no olm-dev needed
RUN apk add --no-cache gcc musl-dev

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG COMMIT=unknown
RUN MAUTRIX_VERSION=$(grep 'maunium.net/go/mautrix ' go.mod | awk '{print $2}') && \
    go build -tags goolm \
        -ldflags="-s -w -X main.Commit=$COMMIT -X 'maunium.net/go/mautrix.GoModVersion=$MAUTRIX_VERSION'" \
        -o mautrix-kleinanzeigen ./cmd/mautrix-kleinanzeigen

FROM alpine:latest

# sqlite is the only runtime dependency when using goolm
RUN apk add --no-cache sqlite-libs ca-certificates tzdata

WORKDIR /app

COPY --from=builder /app/mautrix-kleinanzeigen .

# Mount config.yaml and registration.yaml via volume or bind mount at runtime.
CMD ["./mautrix-kleinanzeigen", "-c", "config.yaml", "-r", "registration.yaml"]
