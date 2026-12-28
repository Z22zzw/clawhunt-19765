# syntax=docker/dockerfile:1
FROM golang:1.22.12-alpine AS builder

ARG SERVICE_CMD=class-api
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/service ./cmd/${SERVICE_CMD}

FROM alpine:3.20
RUN apk add --no-cache ca-certificates wget
COPY --from=builder /out/service /usr/local/bin/service
ENTRYPOINT ["/usr/local/bin/service"]
