module github.com/wargasipil/san_remote/cli

go 1.26.0

require (
	connectrpc.com/connect v1.21.1
	github.com/urfave/cli/v3 v3.14.0
	github.com/wargasipil/san_remote v0.0.0
)

require google.golang.org/protobuf v1.36.12 // indirect

replace github.com/wargasipil/san_remote => ../
