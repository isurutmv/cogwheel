package factories

import (
	"github.com/isurutmv/torque/database/factory"
	"github.com/isurutmv/torque/fake"

	"github.com/isurutmv/torque/examples/blog/app/models"
)

// Comment builds comments with fake data. Set PostID with State.
func Comment() *factory.Factory[models.Comment] {
	return factory.New(models.Comments.Table, func(f *fake.Faker) models.Comment {
		return models.Comment{AuthorName: f.Name(), Body: f.Sentence()}
	})
}
