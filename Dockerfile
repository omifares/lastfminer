# --- Compilation ---
FROM golang:alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-w -s" -o lastfm-miner main.go

# --- Container ---
FROM alpine:latest

# Dependencies
# - ffmpeg: Audio extraction/conversion and ffprobe validation
# - nodejs: JS Runtime for yt-dlp (SABR)
# - python3: yt-dlp and the embedded metadata writer
# - py3-mutagen: ID3 tags and artwork without re-encoding audio
# - curl: To download yt-dlp
RUN apk add --no-cache ffmpeg nodejs python3 py3-mutagen curl ca-certificates && \
    python3 -c 'import mutagen.id3' && \
    curl -fL https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp \
      -o /usr/local/bin/yt-dlp && \
    chmod a+rx /usr/local/bin/yt-dlp

WORKDIR /app
COPY --from=builder /app/lastfm-miner .
COPY templates/ ./templates/

# System-wide config is also readable when Compose runs as UID/GID 1000.
RUN printf '%s\n' '--js-runtimes node' '--remote-components ejs:github' > /etc/yt-dlp.conf

EXPOSE 8080

CMD ["./lastfm-miner"]
