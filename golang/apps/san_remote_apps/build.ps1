#!/usr/bin/env pwsh
# Vet, test, then build bin/san_remote_apps.exe (Windows) and
# bin/san_remote_apps (Linux).
$ErrorActionPreference = "Stop"

$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Push-Location $root
try {
    $version = Get-Date -Format "yyyy.MM.dd-HHmm"

    # The browser bridge this is built on (golang/packages/san_remote and its
    # cli/ module): vet and test it too, since its changes reach every site.
    $bridge = Join-Path $root "../../packages/san_remote"
    $bridgeCLI = Join-Path $bridge "cli"

    Write-Host "vet..."
    foreach ($dir in @($bridge, $bridgeCLI)) {
        Push-Location $dir
        try { go vet ./... } finally { Pop-Location }
        if ($LASTEXITCODE -ne 0) { throw "go vet failed ($dir)" }
    }
    go vet ./...
    if ($LASTEXITCODE -ne 0) { throw "go vet failed" }

    Write-Host "test..."
    foreach ($dir in @($bridge, $bridgeCLI)) {
        Push-Location $dir
        try { go test ./... } finally { Pop-Location }
        if ($LASTEXITCODE -ne 0) { throw "go test failed ($dir)" }
    }
    go test ./...
    if ($LASTEXITCODE -ne 0) { throw "go test failed" }

    New-Item -ItemType Directory -Force -Path "bin" | Out-Null
    $ldflags = "-X main.version=$version"
    # No cgo is needed, and with it on the Linux build would look for a Linux C compiler.
    $env:CGO_ENABLED = "0"

    Write-Host "build windows/amd64..."
    $env:GOOS = "windows"; $env:GOARCH = "amd64"
    go build -ldflags $ldflags -o bin/san_remote_apps.exe ./cmd/san_remote_apps
    if ($LASTEXITCODE -ne 0) { throw "windows build failed" }

    Write-Host "build linux/amd64..."
    $env:GOOS = "linux"; $env:GOARCH = "amd64"
    go build -ldflags $ldflags -o bin/san_remote_apps ./cmd/san_remote_apps
    if ($LASTEXITCODE -ne 0) { throw "linux build failed" }

    Write-Host "built bin/san_remote_apps.exe and bin/san_remote_apps ($version)"
}
finally {
    Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
    Pop-Location
}
