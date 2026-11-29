module github.com/wargasipil/san_vidara

go 1.26.0

require (
	connectrpc.com/connect v1.21.1
	github.com/wargasipil/san_remote v0.0.0-00010101000000-000000000000
)

require google.golang.org/protobuf v1.36.12 // indirect

replace github.com/wargasipil/san_remote => ../san_remote
