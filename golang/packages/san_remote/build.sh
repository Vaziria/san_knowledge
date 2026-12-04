#!/usr/bin/env bash
# Vet and test the package and its cli/ module, then build
# bin/san_remote.exe (Windows) and bin/san_remote (Linux) from cli/.
set -euo pipefail

cd "$(dirname "$0")"

version="$(date +%Y.%m.%d-%H%M)"
ldflags="-X main.version=${version}"

echo "vet..."
go vet ./...
(cd cli && go vet ./...)

echo "test..."
go test ./...
(cd cli && go test ./...)

mkdir -p bin

# No cgo is needed, and with it on the Linux build would look for a Linux C compiler.
export CGO_ENABLED=0

echo "build windows/amd64..."
(cd cli && GOOS=windows GOARCH=amd64 go build -ldflags "${ldflags}" -o ../bin/san_remote.exe ./cmd/san_remote)

echo "build linux/amd64..."
(cd cli && GOOS=linux GOARCH=amd64 go build -ldflags "${ldflags}" -o ../bin/san_remote ./cmd/san_remote)

echo "built bin/san_remote.exe and bin/san_remote (${version})"
