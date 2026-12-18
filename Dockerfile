# Multi-stage static Go build -> ~9 MB scratch container for minimum Cloud Run cold start
FROM golang:1.27-alpine AS builder

RUN apk add --no-cache ca-certificates

WORKDIR /src

COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags="-s -w" -o /out/ginpachi-bot ./cmd/bot


FROM scratch AS runtime

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /out/ginpachi-bot /ginpachi-bot

ENTRYPOINT ["/ginpachi-bot"]
