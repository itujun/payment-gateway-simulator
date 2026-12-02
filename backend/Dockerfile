# syntax=docker/dockerfile:1

# Stage 1: compile binary. Versi Go sama dengan go directive di go.mod.
FROM golang:1.27.4-alpine AS build
WORKDIR /src

# go.mod dan go.sum disalin lebih dulu, jadi layer download hanya diulang bila dependency berubah.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .
# CGO_ENABLED=0: binary statis tanpa libc, bisa jalan di distroless/static.
# -trimpath dan -s -w: buang path lokal dan simbol debug, binary lebih kecil.
# Dua package + -o folder: hasilnya /out/api (server) dan /out/admin (pembuat akun admin).
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/api ./cmd/admin

# Stage 2: hanya binary, tanpa shell dan package manager. Jalan sebagai user nonroot (UID 65532).
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/api /api
# Image tanpa Go dan shell: akun admin dibuat dengan menjalankan binary ini di container, lihat README.
COPY --from=build /out/admin /admin
EXPOSE 8080
# Bentuk exec (array): binary jadi PID 1 dan langsung menerima SIGTERM dari docker stop.
ENTRYPOINT ["/api"]
