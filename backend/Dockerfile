# syntax=docker/dockerfile:1.7
FROM golang:1.27-alpine AS build
WORKDIR /src
RUN apk add --no-cache ca-certificates tzdata
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
  go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
  --mount=type=cache,target=/root/.cache/go-build \
  CGO_ENABLED=0 GOOS=linux go build \
  -trimpath -ldflags="-s -w" -o /out/server ./cmd/server
# scratch has no mkdir: pre-create the WCIF cache dir so a fresh named volume
# mounted there inherits 10001 ownership instead of root's.
RUN mkdir -p /out/cache

FROM scratch
WORKDIR /app
ENV ENV=prod
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=build /out/server ./server
COPY --from=build --chown=10001:10001 /out/cache /cache
USER 10001:10001
EXPOSE 8080
CMD ["./server"]
