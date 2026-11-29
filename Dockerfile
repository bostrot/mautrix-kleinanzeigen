FROM golang:1.22-alpine AS builder

WORKDIR /app

# sqlite3 requires CGO; goolm is pure-Go so no olm-dev needed
RUN apk add --no-cache gcc musl-dev

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN MAUTRIX_VERSION=$(grep 'maunium.net/go/mautrix ' go.mod | awk '{print $2}') && \
    go build -tags goolm \
        -ldflags="-s -w -X 'maunium.net/go/mautrix.GoModVersion=$MAUTRIX_VERSION'" \
        -o mautrix-kleinanzeigen ./cmd/mautrix-kleinanzeigen

FROM alpine:latest

RUN apk add --no-cache \
    sqlite-libs ca-certificates \
    chromium nss freetype harfbuzz ttf-freefont

WORKDIR /app

COPY --from=builder /app/mautrix-kleinanzeigen .

CMD ["./mautrix-kleinanzeigen", "-c", "config.yaml", "-r", "registration.yaml"]
