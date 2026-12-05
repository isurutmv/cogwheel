// Package database connects to PostgreSQL, MySQL/MariaDB and SQLite and provides
// a fluent query builder in the style of Laravel's.
//
//	db, _ := manager.Connection("") // the default connection
//	users, err := db.Table("users").
//		Where("active", true).
//		Where("votes", ">", 100).
//		OrderByDesc("created_at").
//		Limit(10).
//		Get(ctx)
//
// The package works on database/sql and has no third-party dependencies. Your
// project imports the driver it needs (the skeleton does this in
// bootstrap/database.go):
//
//	import _ "github.com/jackc/pgx/v5/stdlib"   // postgres
//	import _ "github.com/go-sql-driver/mysql"   // mysql, mariadb
//	import _ "modernc.org/sqlite"               // sqlite (pure Go, no cgo)
//
// Write `?` placeholders in raw SQL on every driver; they are rewritten to $1, $2
// for PostgreSQL. Use `??` for a literal question mark.
//
// Transactions travel in the context: queries made with the context passed to the
// Transaction callback run inside the transaction, including queries made by the
// ORM, so helpers don't need a separate transaction parameter.
package database
