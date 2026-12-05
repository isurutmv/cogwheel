package database

import (
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Config lists the application's database connections.
type Config struct {
	// Default names the connection used when none is given.
	Default string
	// Connections by name.
	Connections map[string]Connection
	// LogQueries logs every query at debug level (with bindings). Meant for local
	// development.
	LogQueries bool
	// SlowQueryThreshold logs queries slower than this at warn level (0 disables).
	SlowQueryThreshold time.Duration
}

// Connection configures one database connection.
type Connection struct {
	// Driver is "sqlite", "postgres" or "mysql" ("pgsql" and "mariadb" work too).
	Driver string
	// URL is a complete DSN or URL. When set, Host through Options are ignored.
	URL string

	Host     string
	Port     int
	Database string // the database name, or the file path for SQLite
	Username string
	Password string
	// Options are extra driver parameters, such as sslmode for PostgreSQL.
	Options map[string]string

	// ReadHosts are read replicas sharing the settings above. SELECT queries made
	// outside a transaction are spread over them round-robin.
	ReadHosts []string
	// ReadURLs are read replicas given as complete DSNs.
	ReadURLs []string

	MaxOpenConns    int           // default 25 (1 for SQLite :memory:)
	MaxIdleConns    int           // default 10
	ConnMaxLifetime time.Duration // default 30 minutes
	ConnMaxIdleTime time.Duration // default 5 minutes

	// SQLDriver overrides the database/sql driver name. Defaults: "pgx" for
	// postgres, "mysql" for mysql, and "sqlite" or "sqlite3" for sqlite.
	SQLDriver string
}

// driverHelp tells users which import registers a database/sql driver.
var driverHelp = map[string]string{
	Postgres: `_ "github.com/jackc/pgx/v5/stdlib"`,
	MySQL:    `_ "github.com/go-sql-driver/mysql"`,
	SQLite:   `_ "modernc.org/sqlite"`,
}

func (c Connection) sqlDriverName(driver string) (string, error) {
	registered := sql.Drivers()
	if c.SQLDriver != "" {
		if !slices.Contains(registered, c.SQLDriver) {
			return "", fmt.Errorf("database: database/sql driver %q is not registered (import it in your project)", c.SQLDriver)
		}
		return c.SQLDriver, nil
	}
	candidates := map[string][]string{
		Postgres: {"pgx", "pgx/v5", "postgres"},
		MySQL:    {"mysql"},
		SQLite:   {"sqlite", "sqlite3"},
	}[driver]
	for _, name := range candidates {
		if slices.Contains(registered, name) {
			return name, nil
		}
	}
	return "", fmt.Errorf("database: no database/sql driver registered for %s; add this import to your project (bootstrap/database.go):\n\n\t%s", driver, driverHelp[driver])
}

// dsn builds the data source name for host (empty means c.Host).
func (c Connection) dsn(driver, host, basePath string) (string, error) {
	if c.URL != "" && host == "" {
		return c.URL, nil
	}
	if host == "" {
		host = c.Host
	}
	switch driver {
	case SQLite:
		path := c.Database
		if path == "" {
			return "", fmt.Errorf("database: sqlite connection needs a Database file path (or \":memory:\")")
		}
		if path != ":memory:" && !filepath.IsAbs(path) && basePath != "" {
			path = filepath.Join(basePath, path)
		}
		params := url.Values{}
		params.Add("_pragma", "foreign_keys(1)")
		params.Add("_pragma", "busy_timeout(5000)")
		// Write times in a format SQLite and the driver read back; the driver's
		// default is time.Time.String(), which it can't parse once the time has a
		// zone name or a monotonic clock reading.
		params.Set("_time_format", "sqlite")
		if path != ":memory:" {
			params.Add("_pragma", "journal_mode(WAL)")
			params.Add("_pragma", "synchronous(NORMAL)")
			params.Set("_txlock", "immediate")
		}
		for k, v := range c.Options {
			params.Set(k, v)
		}
		return path + "?" + params.Encode(), nil
	case Postgres:
		if host == "" {
			host = "127.0.0.1"
		}
		port := c.Port
		if port == 0 {
			port = 5432
		}
		u := url.URL{Scheme: "postgres", Host: net.JoinHostPort(host, strconv.Itoa(port)), Path: "/" + c.Database}
		if c.Username != "" {
			u.User = url.UserPassword(c.Username, c.Password)
		}
		q := url.Values{}
		q.Set("sslmode", "prefer")
		for k, v := range c.Options {
			q.Set(k, v)
		}
		u.RawQuery = q.Encode()
		return u.String(), nil
	case MySQL:
		if host == "" {
			host = "127.0.0.1"
		}
		port := c.Port
		if port == 0 {
			port = 3306
		}
		params := map[string]string{
			"parseTime": "true",
			"loc":       "UTC",
			"charset":   "utf8mb4",
			"collation": "utf8mb4_unicode_ci",
			"time_zone": "'+00:00'",
		}
		for k, v := range c.Options {
			params[k] = v
		}
		keys := make([]string, 0, len(params))
		for k := range params {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var q []string
		for _, k := range keys {
			q = append(q, k+"="+url.QueryEscape(params[k]))
		}
		cred := c.Username
		if c.Password != "" {
			cred += ":" + c.Password
		}
		return fmt.Sprintf("%s@tcp(%s)/%s?%s", cred, net.JoinHostPort(host, strconv.Itoa(port)), c.Database, strings.Join(q, "&")), nil
	}
	return "", fmt.Errorf("database: unsupported driver %q", driver)
}

func (c Connection) configure(db *sql.DB, driver string) {
	open, idle := c.MaxOpenConns, c.MaxIdleConns
	if open == 0 {
		open = 25
	}
	if driver == SQLite && strings.HasPrefix(c.Database, ":memory:") && c.URL == "" {
		open = 1 // every connection would get its own empty in-memory database
	}
	if idle == 0 {
		idle = 10
	}
	if idle > open {
		idle = open
	}
	life, idleTime := c.ConnMaxLifetime, c.ConnMaxIdleTime
	if life == 0 {
		life = 30 * time.Minute
	}
	if idleTime == 0 {
		idleTime = 5 * time.Minute
	}
	db.SetMaxOpenConns(open)
	db.SetMaxIdleConns(idle)
	db.SetConnMaxLifetime(life)
	db.SetConnMaxIdleTime(idleTime)
}
