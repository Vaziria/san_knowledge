#!/usr/bin/env bash
# Vet, test, then build bin/san_remote_apps.exe (Windows) and
# bin/san_remote_apps (Linux).
set -euo pipefail

cd "$(dirname "$0")"

version="$(date +%Y.%m.%d-%H%M)"
ldflags="-X main.version=${version}"

# The browser bridge this is built on (golang/packages/san_remote and its
# cli/ module): vet and test it too, since its changes reach every site.
bridge=../../packages/san_remote

echo "vet..."
(cd "$bridge" && go vet ./...)
(cd "$bridge/cli" && go vet ./...)
go vet ./...

echo "test..."
(cd "$bridge" && go test ./...)
(cd "$bridge/cli" && go test ./...)
go test ./...

mkdir -p bin

# No cgo is needed, and with it on the Linux build would look for a Linux C compiler.
export CGO_ENABLED=0

echo "build windows/amd64..."
GOOS=windows GOARCH=amd64 go build -ldflags "${ldflags}" -o bin/san_remote_apps.exe ./cmd/san_remote_apps

echo "build linux/amd64..."
GOOS=linux GOARCH=amd64 go build -ldflags "${ldflags}" -o bin/san_remote_apps ./cmd/san_remote_apps

echo "built bin/san_remote_apps.exe and bin/san_remote_apps (${version})"
