module github.com/wargasipil/san_vidara

go 1.26.0

require (
	connectrpc.com/connect v1.21.1
	github.com/wargasipil/san_hls v0.0.0
)

require github.com/wargasipil/san_remote v0.1.0 // indirect

require (
	github.com/wargasipil/san_remote_apps v0.0.0
	google.golang.org/protobuf v1.36.12 // indirect
)

replace github.com/wargasipil/san_remote => ../san_remote

replace github.com/wargasipil/san_remote_apps => ../../apps/san_remote_apps

replace github.com/wargasipil/san_remote/cli => ../san_remote/cli

replace github.com/wargasipil/san_hls => ../san_hls
