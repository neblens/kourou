module github.com/neblens/kourou/client

go 1.27

require github.com/neblens/kourou/core v0.0.0

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	go.opentelemetry.io/otel v1.48.0 // indirect
	go.opentelemetry.io/otel/log v1.48.0 // indirect
)

replace github.com/neblens/kourou/core => ../core
