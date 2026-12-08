package factories

import (
	"github.com/isurutmv/cogwheel/database/factory"
	"github.com/isurutmv/cogwheel/fake"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
)

// Comment builds comments with fake data. Set PostID with State.
func Comment() *factory.Factory[models.Comment] {
	return factory.New(models.Comments.Table, func(f *fake.Faker) models.Comment {
		return models.Comment{AuthorName: f.Name(), Body: f.Sentence()}
	})
}
