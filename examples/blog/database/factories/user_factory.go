// Package factories builds models with fake data for seeders and tests.
package factories

import (
	"github.com/isurutmv/torque/database/factory"
	"github.com/isurutmv/torque/fake"

	"github.com/isurutmv/torque/examples/blog/app/models"
)

// User builds users with fake data:
//
//	user, err := factories.User().Create(ctx)
func User() *factory.Factory[models.User] {
	return factory.New(models.Users.Table, func(f *fake.Faker) models.User {
		return models.User{
			Name:     f.Name(),
			Email:    f.Unique(f.Email),
			Password: f.Password(), // stored as given; password hashing arrives with auth
		}
	})
}
