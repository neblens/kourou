module github.com/neblens/kourou/server/admin

go 1.27

require (
	github.com/neblens/kourou/client v0.0.0
	github.com/neblens/kourou/core v0.0.0
	github.com/neblens/kourou/server/common v0.0.0
)

require (
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/pgx/v5 v5.13.0 // indirect
	github.com/jackc/puddle/v2 v2.2.3 // indirect
	golang.org/x/sync v0.22.0 // indirect
	golang.org/x/text v0.41.0 // indirect
)

replace github.com/neblens/kourou/core => ../../core

replace github.com/neblens/kourou/server/common => ../common

replace github.com/neblens/kourou/client => ../../client
