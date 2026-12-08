package factories

import (
	"github.com/isurutmv/cogwheel/database/factory"
	"github.com/isurutmv/cogwheel/fake"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
)

// Post builds posts with fake data. Set UserID with State, or use PostBy.
func Post() *factory.Factory[models.Post] {
	return factory.New(models.Posts.Table, func(f *fake.Faker) models.Post {
		return models.Post{
			Title:     f.Title(),
			Body:      f.Text(3),
			Published: f.Chance(80),
		}
	})
}

// PostBy builds posts written by user.
func PostBy(user *models.User) *factory.Factory[models.Post] {
	return Post().State(func(p *models.Post) { p.UserID = user.ID })
}
