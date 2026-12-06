#!/usr/bin/env bash
# build the page, then vet, test, and build the san_piano tool. MIDI input
# works on Windows only, so only the Windows binary is built.
set -euo pipefail
cd "$(dirname "$0")"

# The page (web/) is embedded in the binary from server/dist; its unit tests
# (editing, not angka) run first.
(cd web && { [ -d node_modules ] || npm ci; } && npm test && npm run build)

go vet ./...
# With web/node_modules in place, the MusicXML schema check must run, not skip.
SAN_PIANO_SCHEMA=1 go test ./...

mkdir -p bin
GOOS=windows GOARCH=amd64 go build -o bin/san_piano.exe ./cmd/san_piano

echo "built bin/san_piano.exe"
