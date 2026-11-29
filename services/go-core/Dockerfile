FROM golang:1.27-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server \
    && mkdir -p /out/blobs

FROM gcr.io/distroless/static-debian12:nonroot

WORKDIR /app
COPY --from=builder /out/server /app/server
# Pre-create /data/blobs owned by nonroot (65532) so fresh Docker named volumes inherit nonroot ownership.
COPY --from=builder --chown=65532:65532 /out/blobs /data/blobs

EXPOSE 8081
USER nonroot:nonroot
ENTRYPOINT ["/app/server"]
CMD ["--mode=all"]
