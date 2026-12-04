module github.com/wargasipil/san_avtub

go 1.26.0

require (
	connectrpc.com/connect v1.21.1
	github.com/antchfx/htmlquery v1.3.7
	github.com/google/wire v0.7.0
	github.com/wargasipil/san_btree v0.0.0-00010101000000-000000000000
	google.golang.org/protobuf v1.36.12
)

require (
	cloud.google.com/go/auth v0.24.1-0.20261001053825-dbc26066f70a // indirect
	cloud.google.com/go/auth/oauth2adapt v0.3.0 // indirect
	cloud.google.com/go/compute/metadata v0.10.0 // indirect
	cloud.google.com/go/iam v1.14.0 // indirect
	cloud.google.com/go/secretmanager v1.24.0 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/felixge/httpsnoop v1.1.0 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/godbus/dbus/v5 v5.2.4 // indirect
	github.com/google/s2a-go v0.1.11 // indirect
	github.com/googleapis/enterprise-certificate-proxy v0.3.23 // indirect
	github.com/googleapis/gax-go/v2 v2.27.0 // indirect
	github.com/wargasipil/san_hls v0.0.0 // indirect
	github.com/yuin/goldmark v1.8.6 // indirect
	go.opentelemetry.io/auto/sdk v1.2.1 // indirect
	go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc v0.67.0 // indirect
	go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp v0.69.0 // indirect
	go.opentelemetry.io/otel v1.47.0 // indirect
	go.opentelemetry.io/otel/log v1.47.0 // indirect
	go.opentelemetry.io/otel/metric v1.47.0 // indirect
	go.opentelemetry.io/otel/trace v1.47.0 // indirect
	golang.org/x/crypto v0.58.0 // indirect
	golang.org/x/image v0.45.0 // indirect
	golang.org/x/oauth2 v0.37.0 // indirect
	golang.org/x/sync v0.24.0 // indirect
	golang.org/x/time v0.16.0 // indirect
	google.golang.org/api v0.304.0 // indirect
	google.golang.org/genproto v0.0.0-20261012220534-4341edf3f941 // indirect
	google.golang.org/genproto/googleapis/api v0.0.0-20261012220534-4341edf3f941 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261012220534-4341edf3f941 // indirect
	google.golang.org/grpc v1.84.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

require (
	github.com/antchfx/xpath v1.3.9 // indirect
	github.com/edsrzf/mmap-go v1.2.0 // indirect
	github.com/golang/groupcache v0.0.0-20210331224755-41bb18bfe9da // indirect
	github.com/urfave/cli/v3 v3.14.0
	github.com/wargasipil/san_ascii v0.0.0-00010101000000-000000000000
	github.com/wargasipil/san_awake v0.0.0-00010101000000-000000000000
	github.com/wargasipil/san_byse v0.0.0-00010101000000-000000000000
	github.com/wargasipil/san_config v0.0.0-00010101000000-000000000000
	github.com/wargasipil/san_dood v0.0.0-00010101000000-000000000000
	github.com/wargasipil/san_moviemov v0.0.0-00010101000000-000000000000
	github.com/wargasipil/san_remote v0.0.0
	github.com/wargasipil/san_remote_apps v0.0.0
	github.com/wargasipil/san_vidara v0.0.0-00010101000000-000000000000
	github.com/wargasipil/san_vidhide v0.0.0-00010101000000-000000000000
	golang.org/x/net v0.61.0 // indirect
	golang.org/x/sys v0.49.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)

replace github.com/wargasipil/san_btree => ../san_btree

replace github.com/wargasipil/san_config => ../san_config

replace github.com/wargasipil/san_vidara => ../san_vidara

replace github.com/wargasipil/san_remote => ../san_remote

replace github.com/wargasipil/san_moviemov => ../san_moviemov

replace github.com/wargasipil/san_awake => ../san_awake

replace github.com/wargasipil/san_byse => ../san_byse

replace github.com/wargasipil/san_vidhide => ../san_vidhide

replace github.com/wargasipil/san_dood => ../san_dood

replace github.com/wargasipil/san_ascii => ../san_ascii

replace github.com/wargasipil/san_remote_apps => ../../apps/san_remote_apps

replace github.com/wargasipil/san_remote/cli => ../san_remote/cli

replace github.com/wargasipil/san_hls => ../san_hls
