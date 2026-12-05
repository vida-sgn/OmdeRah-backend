# syntax=docker/dockerfile:1

FROM golang:alpine AS builder
WORKDIR /app
ENV GOPROXY=https://goproxy.cn,https://proxy.golang.org,direct
ENV GODEBUG=http2client=0

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /omderah-server ./cmd/server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app

COPY --from=builder /omderah-server /app/omderah-server
RUN mkdir -p /app/data /app/uploads

ENV OMDERAH_DB=/app/data/omderah.db
ENV OMDERAH_UPLOAD_DIR=/app/uploads

EXPOSE 8080
ENTRYPOINT ["/app/omderah-server"]
