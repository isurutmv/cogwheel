package database

import (
	"database/sql"
	"errors"
)

// ErrNotFound is returned when a query for one record finds none. It renders as a
// 404 when returned from an HTTP handler, and errors.Is(err, sql.ErrNoRows) also
// matches it.
var ErrNotFound error = notFound{}

type notFound struct{}

func (notFound) Error() string        { return "record not found" }
func (notFound) StatusCode() int      { return 404 }
func (notFound) Is(target error) bool { return target == sql.ErrNoRows }

// ErrStop stops Chunk and ChunkByID early without an error.
var ErrStop = errors.New("database: stop")
