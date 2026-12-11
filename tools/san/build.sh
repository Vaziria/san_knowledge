#!/usr/bin/env bash
# vet and test bin/san (tools/san), then build bin/san (Linux) and
# bin/san.exe (Windows) in the repo root's bin/, next to bin/knowledge.
set -euo pipefail
cd "$(dirname "$0")"

unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
  echo "not gofmt-ed: $unformatted" >&2
  exit 1
fi

go vet ./...
GOOS=windows go vet ./...
go test -count=1 ./...

mkdir -p ../../bin
GOOS=linux GOARCH=amd64 go build -o ../../bin/san .
GOOS=windows GOARCH=amd64 go build -o ../../bin/san.exe .

echo "built bin/san and bin/san.exe"
