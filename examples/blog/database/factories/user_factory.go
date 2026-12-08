// Package factories builds models with fake data for seeders and tests.
package factories

import (
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/database/factory"
	"github.com/isurutmv/cogwheel/fake"
	"github.com/isurutmv/cogwheel/hash"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
)

// password is the hash of "password", made once: hashing at full cost for every
// fake user would make seeding and tests slow.
var password = sync.OnceValue(func() string { return hash.MustMake("password") })

// User builds verified users with fake data, whose password is "password":
//
//	user, err := factories.User().Create(ctx)
func User() *factory.Factory[models.User] {
	return factory.New(models.Users.Table, func(f *fake.Faker) models.User {
		now := time.Now()
		return models.User{
			Name:            f.Name(),
			Email:           f.Unique(f.Email),
			EmailVerifiedAt: &now,
			Password:        password(),
		}
	})
}

// UnverifiedUser builds users whose email address isn't verified yet.
func UnverifiedUser() *factory.Factory[models.User] {
	return User().State(func(u *models.User) { u.EmailVerifiedAt = nil })
}
