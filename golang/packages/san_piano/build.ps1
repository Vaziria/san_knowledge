# build the page, then vet, test, and build the san_piano tool. MIDI input
# works on Windows only, so only the Windows binary is built.
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot

# The page (web/) is embedded in the binary from server/dist; its unit tests
# (editing, not angka) run first.
Push-Location web
if (-not (Test-Path node_modules)) { npm ci; if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE } }
npm test
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
npm run build
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
Pop-Location

go vet ./...
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

# With web/node_modules in place, the MusicXML schema check must run, not skip.
$env:SAN_PIANO_SCHEMA = '1'
go test ./...
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
Remove-Item Env:SAN_PIANO_SCHEMA

New-Item -ItemType Directory -Force bin | Out-Null

$env:GOOS = 'windows'; $env:GOARCH = 'amd64'
go build -o bin/san_piano.exe ./cmd/san_piano
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Remove-Item Env:GOOS, Env:GOARCH
Write-Host 'built bin/san_piano.exe'
