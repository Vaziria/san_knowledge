module github.com/wargasipil/san_remote_app

go 1.26.0

require (
	connectrpc.com/connect v1.21.1
	github.com/urfave/cli/v3 v3.14.0
	github.com/wargasipil/san_remote v0.0.0
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/yuin/goldmark v1.8.6 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace github.com/wargasipil/san_remote => ../../packages/san_remote
