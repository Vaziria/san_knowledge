# vet and test bin/san (tools/san), then build bin/san.exe (Windows) and
# bin/san (Linux) in the repo root's bin/, next to bin/knowledge.
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot

gofmt -l . | ForEach-Object { Write-Error "not gofmt-ed: $_" }

go vet ./...
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

$env:GOOS = 'linux'
go vet ./...
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
Remove-Item Env:GOOS

go test -count=1 ./...
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

New-Item -ItemType Directory -Force ../../bin | Out-Null

# Windows can't overwrite a running exe, but it can rename it.
if (Test-Path ../../bin/san.exe) {
    try { Move-Item -Force ../../bin/san.exe ../../bin/san.exe~ } catch { }
}

$env:GOOS = 'windows'; $env:GOARCH = 'amd64'
go build -o ../../bin/san.exe .
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

$env:GOOS = 'linux'; $env:GOARCH = 'amd64'
go build -o ../../bin/san .
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
Remove-Item Env:GOOS, Env:GOARCH

Write-Output 'built bin/san.exe and bin/san'
