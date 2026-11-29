// An empty module on purpose: it keeps the extension (and its node_modules,
// which npm fills with thousands of folders) out of the san_remote Go module,
// so `go vet ./...`, `go test ./...` and the tower's dev --watch never walk it.
module github.com/wargasipil/san_remote/extension

go 1.26.0
