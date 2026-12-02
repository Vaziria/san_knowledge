#!/usr/bin/env bash
# Vet, test, then build bin/san_ai_bridge.exe (Windows) and bin/san_ai_bridge (Linux).
set -euo pipefail

cd "$(dirname "$0")"

version="$(date +%Y.%m.%d-%H%M)"
ldflags="-X main.version=${version}"

echo "vet..."
go vet ./...

echo "test..."
go test ./...

mkdir -p bin

# No cgo is needed, and with it on the Linux build would look for a Linux C compiler.
export CGO_ENABLED=0

echo "build windows/amd64..."
GOOS=windows GOARCH=amd64 go build -ldflags "${ldflags}" -o bin/san_ai_bridge.exe ./cmd/san_ai_bridge

echo "build linux/amd64..."
GOOS=linux GOARCH=amd64 go build -ldflags "${ldflags}" -o bin/san_ai_bridge ./cmd/san_ai_bridge

echo "built bin/san_ai_bridge.exe and bin/san_ai_bridge (${version})"
