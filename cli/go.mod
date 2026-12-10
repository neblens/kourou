module github.com/neblens/kourou/cli

go 1.27

require (
	github.com/neblens/kourou/client v0.0.0
	github.com/neblens/kourou/core v0.0.0
	github.com/spf13/cobra v1.10.2
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/spf13/pflag v1.0.9 // indirect
	go.opentelemetry.io/otel v1.48.0 // indirect
	go.opentelemetry.io/otel/log v1.48.0 // indirect
)

replace github.com/neblens/kourou/client => ../client

replace github.com/neblens/kourou/core => ../core
