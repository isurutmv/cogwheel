// Package factory builds models with fake data for seeders and tests:
//
//	func User() *factory.Factory[models.User] {
//		return factory.New(models.Users.Table, func(f *fake.Faker) models.User {
//			return models.User{Name: f.Name(), Email: f.Unique(f.Email)}
//		})
//	}
//
//	admin, err := factories.User().State(func(u *models.User) { u.Admin = true }).Create(ctx)
//	users, err := factories.User().CreateMany(ctx, 10)
package factory

import (
	"context"

	"github.com/isurutmv/cogwheel/fake"
	"github.com/isurutmv/cogwheel/orm"
)

// Factory makes models of type T. Methods that configure it return a copy, so a
// base factory can be shared.
type Factory[T any] struct {
	table  *orm.Table[T]
	def    func(f *fake.Faker) T
	faker  *fake.Faker
	states []func(m *T)
	seq    []func(m *T)
	after  []func(ctx context.Context, m *T) error
}

// New creates a factory. def returns a model filled with fake data.
func New[T any](table *orm.Table[T], def func(f *fake.Faker) T) *Factory[T] {
	return &Factory[T]{table: table, def: def, faker: fake.New()}
}

func (f *Factory[T]) clone() *Factory[T] {
	c := *f
	c.states = append(([]func(*T))(nil), f.states...)
	c.seq = append(([]func(*T))(nil), f.seq...)
	c.after = append(([]func(context.Context, *T) error)(nil), f.after...)
	return &c
}

// State adds a change applied to every model, after the definition.
func (f *Factory[T]) State(fn func(m *T)) *Factory[T] {
	c := f.clone()
	c.states = append(c.states, fn)
	return c
}

// Sequence applies fns in turn to successive models: with two functions the
// first model gets the first, the second the second, the third the first again.
func (f *Factory[T]) Sequence(fns ...func(m *T)) *Factory[T] {
	c := f.clone()
	c.seq = fns
	return c
}

// AfterCreating runs fn after each model is inserted, to create related records.
func (f *Factory[T]) AfterCreating(fn func(ctx context.Context, m *T) error) *Factory[T] {
	c := f.clone()
	c.after = append(c.after, fn)
	return c
}

// WithFaker uses a specific Faker, for example fake.Seeded(1) for repeatable data.
func (f *Factory[T]) WithFaker(fk *fake.Faker) *Factory[T] {
	c := f.clone()
	c.faker = fk
	return c
}

// Faker returns the factory's Faker.
func (f *Factory[T]) Faker() *fake.Faker { return f.faker }

func (f *Factory[T]) make(i int) T {
	m := f.def(f.faker)
	for _, s := range f.states {
		s(&m)
	}
	if len(f.seq) > 0 {
		f.seq[i%len(f.seq)](&m)
	}
	return m
}

// Make builds a model without saving it.
func (f *Factory[T]) Make() T { return f.make(0) }

// MakeMany builds n models without saving them.
func (f *Factory[T]) MakeMany(n int) []T {
	out := make([]T, n)
	for i := range out {
		out[i] = f.make(i)
	}
	return out
}

// Create builds and inserts a model.
func (f *Factory[T]) Create(ctx context.Context) (*T, error) {
	ms, err := f.CreateMany(ctx, 1)
	if err != nil {
		return nil, err
	}
	return ms[0], nil
}

// CreateMany builds and inserts n models.
func (f *Factory[T]) CreateMany(ctx context.Context, n int) ([]*T, error) {
	out := make([]*T, 0, n)
	for i := 0; i < n; i++ {
		m, err := f.table.Create(ctx, f.make(i))
		if err != nil {
			return out, err
		}
		for _, fn := range f.after {
			if err := fn(ctx, m); err != nil {
				return out, err
			}
		}
		out = append(out, m)
	}
	return out, nil
}

// MustCreate is Create that panics on error, for tests.
func (f *Factory[T]) MustCreate(ctx context.Context) *T {
	m, err := f.Create(ctx)
	if err != nil {
		panic(err)
	}
	return m
}
