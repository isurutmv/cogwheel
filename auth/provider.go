package auth

import (
	"context"
	"errors"
	"reflect"
	"strconv"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/orm"
)

func isNotFound(err error) bool { return errors.Is(err, database.ErrNotFound) }

// ORMOptions names the columns the ORM provider uses.
type ORMOptions struct {
	Login           string // default "email"
	Password        string // default "password"
	RememberToken   string // default "remember_token"
	EmailVerifiedAt string // default "email_verified_at"
}

type column string

func (c column) Name() string { return string(c) }

type ormProvider[T any, P interface {
	*T
	Authenticatable
}] struct {
	t       *orm.Table[T]
	o       ORMOptions
	intKey  bool
	uintKey bool
}

// ORM returns a Provider backed by a generated table, for a model whose pointer
// type implements Authenticatable:
//
//	auth.ORM[models.User](models.Users.Table)
func ORM[T any, P interface {
	*T
	Authenticatable
}](table *orm.Table[T], opts ...ORMOptions) Provider {
	var o ORMOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	def := func(s *string, v string) {
		if *s == "" {
			*s = v
		}
	}
	def(&o.Login, "email")
	def(&o.Password, "password")
	def(&o.RememberToken, "remember_token")
	def(&o.EmailVerifiedAt, "email_verified_at")
	p := &ormProvider[T, P]{t: table, o: o}
	s := table.Schema()
	for i, c := range s.Columns {
		if c == s.PrimaryKey {
			switch reflect.TypeOf(s.Fields(new(T))[i]).Elem().Kind() {
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
				p.intKey = true
			case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
				p.uintKey = true
			}
		}
	}
	return p
}

// key converts IDs that arrive as strings or JSON numbers (from sessions and
// tokens) to the primary key's type.
func (p *ormProvider[T, P]) key(id any) (any, bool) {
	switch v := id.(type) {
	case string:
		switch {
		case p.intKey:
			n, err := strconv.ParseInt(v, 10, 64)
			return n, err == nil
		case p.uintKey:
			n, err := strconv.ParseUint(v, 10, 64)
			return n, err == nil
		}
	case float64:
		if p.intKey || p.uintKey {
			return int64(v), v == float64(int64(v))
		}
	}
	return id, true
}

func (p *ormProvider[T, P]) ByID(ctx context.Context, id any) (Authenticatable, error) {
	k, ok := p.key(id)
	if !ok {
		return nil, ErrUserNotFound
	}
	m, err := p.t.Find(ctx, k)
	if isNotFound(err) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	return P(m), nil
}

func (p *ormProvider[T, P]) ByLogin(ctx context.Context, login string) (Authenticatable, error) {
	m, err := p.t.Where(database.Eq(p.t.TableName()+"."+p.o.Login, login)).First(ctx)
	if isNotFound(err) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	return P(m), nil
}

func (p *ormProvider[T, P]) Save(ctx context.Context, u Authenticatable, fields ...string) error {
	m, ok := u.(P)
	if !ok {
		return errors.New("auth: Save got a user of another type")
	}
	cols := make([]orm.Columner, 0, len(fields))
	for _, f := range fields {
		switch f {
		case FieldPassword:
			cols = append(cols, column(p.o.Password))
		case FieldRememberToken:
			cols = append(cols, column(p.o.RememberToken))
		case FieldEmailVerifiedAt:
			cols = append(cols, column(p.o.EmailVerifiedAt))
		default:
			cols = append(cols, column(f))
		}
	}
	return p.t.Save(ctx, (*T)(m), cols...)
}
