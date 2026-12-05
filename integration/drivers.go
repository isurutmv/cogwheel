// Package integration runs Torque's database layer against real databases.
//
// SQLite always runs. Set TORQUE_TEST_POSTGRES and TORQUE_TEST_MYSQL to DSNs to
// include those servers, for example:
//
//	TORQUE_TEST_POSTGRES='postgres://postgres:secret@127.0.0.1:55432/torque?sslmode=disable' \
//	TORQUE_TEST_MYSQL='root:secret@tcp(127.0.0.1:53306)/torque?parseTime=true' \
//	go test ./...
package integration

import (
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)
