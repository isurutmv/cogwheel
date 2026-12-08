// Package integration runs Cogwheel's database layer against real databases.
//
// SQLite always runs. Set COGWHEEL_TEST_POSTGRES and COGWHEEL_TEST_MYSQL to DSNs to
// include those servers, for example:
//
//	COGWHEEL_TEST_POSTGRES='postgres://postgres:secret@127.0.0.1:55432/cogwheel?sslmode=disable' \
//	COGWHEEL_TEST_MYSQL='root:secret@tcp(127.0.0.1:53306)/cogwheel?parseTime=true' \
//	go test ./...
package integration

import (
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)
