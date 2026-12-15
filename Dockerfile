# Shared build stage — compiles all 4 binaries at once
FROM golang:1.27-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o operator ./cmd/operator && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o gateway  ./cmd/gateway  && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o api      ./cmd/api      && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o webhook  ./cmd/webhook

# forge-operator
FROM alpine:3.19 AS forge-operator
RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=builder /app/operator .
USER 65534
ENTRYPOINT ["/app/operator"]

# forge-gateway
FROM alpine:3.19 AS forge-gateway
RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=builder /app/gateway .
USER 65534
ENTRYPOINT ["/app/gateway"]

# forge-api
FROM alpine:3.19 AS forge-api
RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=builder /app/api .
USER 65534
ENTRYPOINT ["/app/api"]

# forge-webhook
FROM alpine:3.19 AS forge-webhook
RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=builder /app/webhook .
USER 65534
ENTRYPOINT ["/app/webhook"]
