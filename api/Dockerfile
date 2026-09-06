# --- build ---
FROM golang:1.27-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server
# pre-create the cache dir so it lands in the final image with the right owner
RUN mkdir -p /out/cache

# --- run ---
# distroless static works: the binary is CGO-free and embeds tzdata
# (time/tzdata) and the migrations (embed.FS).
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/server /server
COPY --from=build --chown=nonroot:nonroot /out/cache /cache

# WCIF cache; mount a volume here in compose so it survives restarts.
ENV WCIF_CACHE_DIR=/cache
VOLUME ["/cache"]

EXPOSE 8080
ENTRYPOINT ["/server"]
