package orm

import (
	"context"
	"crypto/rand"
	"database/sql/driver"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/isurutmv/cogwheel/database"
)

// Model gives a struct an auto-incrementing ID and timestamps. Embed it:
//
//	type Post struct {
//		orm.Model
//		Title string `json:"title"`
//	}
type Model struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// UUIDModel is Model with a UUID primary key, generated (version 7, time-ordered)
// on create when empty.
type UUIDModel struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SoftDeletes makes Delete set deleted_at instead of removing the row. Queries
// skip soft-deleted rows unless you call WithTrashed or OnlyTrashed.
type SoftDeletes struct {
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

// Trashed reports whether the model is soft deleted.
func (s SoftDeletes) Trashed() bool { return s.DeletedAt != nil }

// ErrNotFound is returned when a record doesn't exist. Returned from an HTTP
// handler it renders a 404.
var ErrNotFound = database.ErrNotFound

// Hooks: implement any of these on a model's pointer type and the ORM calls them
// around Create, Save and Delete. Returning an error from a Before hook cancels
// the operation.
type (
	BeforeCreateHook interface {
		BeforeCreate(ctx context.Context) error
	}
	AfterCreateHook interface {
		AfterCreate(ctx context.Context) error
	}
	BeforeUpdateHook interface {
		BeforeUpdate(ctx context.Context) error
	}
	AfterUpdateHook interface {
		AfterUpdate(ctx context.Context) error
	}
	BeforeSaveHook interface {
		BeforeSave(ctx context.Context) error
	}
	AfterSaveHook interface {
		AfterSave(ctx context.Context) error
	}
	BeforeDeleteHook interface {
		BeforeDelete(ctx context.Context) error
	}
	AfterDeleteHook interface {
		AfterDelete(ctx context.Context) error
	}
)

// JSON stores any value as a JSON column:
//
//	type Post struct {
//		orm.Model
//		Meta orm.JSON[PostMeta] `json:"meta"`
//	}
//
//	post.Meta.Data.Tags = append(post.Meta.Data.Tags, "go")
type JSON[V any] struct {
	Data V
}

// Value encodes the value for the database.
func (j JSON[V]) Value() (driver.Value, error) {
	b, err := json.Marshal(j.Data)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan decodes a database value. NULL leaves the zero value.
func (j *JSON[V]) Scan(src any) error {
	var zero V
	j.Data = zero
	switch v := src.(type) {
	case nil:
		return nil
	case []byte:
		if len(v) == 0 {
			return nil
		}
		return json.Unmarshal(v, &j.Data)
	case string:
		if v == "" {
			return nil
		}
		return json.Unmarshal([]byte(v), &j.Data)
	}
	return fmt.Errorf("orm: can't scan %T into JSON", src)
}

// MarshalJSON encodes the wrapped value (not the wrapper).
func (j JSON[V]) MarshalJSON() ([]byte, error) { return json.Marshal(j.Data) }

// UnmarshalJSON decodes into the wrapped value.
func (j *JSON[V]) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &j.Data) }

// NewUUID returns a random, time-ordered version 7 UUID.
func NewUUID() string {
	var u [16]byte
	if _, err := rand.Read(u[:]); err != nil {
		panic(err)
	}
	var ms [8]byte
	binary.BigEndian.PutUint64(ms[:], uint64(time.Now().UnixMilli()))
	copy(u[:6], ms[2:])
	u[6] = (u[6] & 0x0f) | 0x70
	u[8] = (u[8] & 0x3f) | 0x80
	h := hex.EncodeToString(u[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// Resolver hands out connections by name. *database.Manager implements it.
type Resolver interface {
	Connection(name string) (*database.DB, error)
}

type single struct{ db *database.DB }

func (s single) Connection(string) (*database.DB, error) { return s.db, nil }

var resolver Resolver

// Use sets the resolver tables use to find their connection. Call it once at
// startup (the DatabaseServiceProvider does).
func Use(r Resolver) { resolver = r }

// UseDB makes every table use db. Handy in tests and small programs.
func UseDB(db *database.DB) { resolver = single{db} }

var errNoResolver = errors.New("orm: no database connection; call orm.Use (the DatabaseServiceProvider does this at boot)")

func connection(name string) (*database.DB, error) {
	if resolver == nil {
		return nil, errNoResolver
	}
	return resolver.Connection(name)
}

// DB returns a connection from the resolver: the default one, or the named one.
// Use it for query-builder or raw SQL work next to the ORM.
func DB(name ...string) (*database.DB, error) {
	n := ""
	if len(name) > 0 {
		n = name[0]
	}
	return connection(n)
}

// Transaction runs fn in a transaction on the default connection (or the named
// one). ORM calls made with the context passed to fn are part of it:
//
//	err := orm.Transaction(ctx, func(ctx context.Context) error {
//		post, err := models.Posts.Create(ctx, post)
//		if err != nil {
//			return err // rolls back
//		}
//		return models.Posts.Tags.Sync(ctx, post, tagIDs)
//	})
func Transaction(ctx context.Context, fn func(ctx context.Context) error, connection ...string) error {
	db, err := DB(connection...)
	if err != nil {
		return err
	}
	return db.Transaction(ctx, fn)
}
