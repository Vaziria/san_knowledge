#!/usr/bin/env pwsh
# Vet and test the package and its cli/ module, then build
# bin/san_remote.exe (Windows) and bin/san_remote (Linux) from cli/.
$ErrorActionPreference = "Stop"

$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Push-Location $root
try {
    $version = Get-Date -Format "yyyy.MM.dd-HHmm"
    $cli = Join-Path $root "cli"

    Write-Host "vet..."
    go vet ./...
    if ($LASTEXITCODE -ne 0) { throw "go vet failed" }
    Push-Location $cli
    try { go vet ./... } finally { Pop-Location }
    if ($LASTEXITCODE -ne 0) { throw "go vet failed (cli)" }

    Write-Host "test..."
    go test ./...
    if ($LASTEXITCODE -ne 0) { throw "go test failed" }
    Push-Location $cli
    try { go test ./... } finally { Pop-Location }
    if ($LASTEXITCODE -ne 0) { throw "go test failed (cli)" }

    New-Item -ItemType Directory -Force -Path "bin" | Out-Null
    $ldflags = "-X main.version=$version"
    # No cgo is needed, and with it on the Linux build would look for a Linux C compiler.
    $env:CGO_ENABLED = "0"

    Push-Location $cli
    try {
        Write-Host "build windows/amd64..."
        $env:GOOS = "windows"; $env:GOARCH = "amd64"
        go build -ldflags $ldflags -o ../bin/san_remote.exe ./cmd/san_remote
        if ($LASTEXITCODE -ne 0) { throw "windows build failed" }

        Write-Host "build linux/amd64..."
        $env:GOOS = "linux"; $env:GOARCH = "amd64"
        go build -ldflags $ldflags -o ../bin/san_remote ./cmd/san_remote
        if ($LASTEXITCODE -ne 0) { throw "linux build failed" }
    }
    finally { Pop-Location }

    Write-Host "built bin/san_remote.exe and bin/san_remote ($version)"
}
finally {
    Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
    Pop-Location
}
