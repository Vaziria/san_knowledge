module github.com/wargasipil/san_ascii_app

go 1.26.0

require golang.org/x/image v0.45.0 // indirect

require (
	github.com/wargasipil/san_ascii v0.0.0-00010101000000-000000000000
	golang.org/x/sys v0.47.0 // indirect
	golang.org/x/text v0.41.0 // indirect
)

replace github.com/wargasipil/san_ascii => ../../packages/san_ascii
