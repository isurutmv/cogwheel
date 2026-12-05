package seeders

import (
	"context"

	"github.com/isurutmv/torque/database"
	"github.com/isurutmv/torque/fake"

	"github.com/isurutmv/torque/examples/blog/app/models"
	"github.com/isurutmv/torque/examples/blog/database/factories"
)

// BlogSeeder creates authors, tagged posts and comments.
type BlogSeeder struct{}

// Run seeds the blog.
func (BlogSeeder) Run(ctx context.Context, db *database.DB) error {
	var tagIDs []int64
	for _, name := range []string{"go", "databases", "web", "tutorial", "news"} {
		tag, err := models.Tags.FirstOrCreate(ctx, models.Tag{Name: name}, models.Tags.Name)
		if err != nil {
			return err
		}
		tagIDs = append(tagIDs, tag.ID)
	}
	users, err := factories.User().CreateMany(ctx, 3)
	if err != nil {
		return err
	}
	f := fake.New()
	for _, u := range users {
		posts, err := factories.PostBy(u).CreateMany(ctx, 4)
		if err != nil {
			return err
		}
		for _, p := range posts {
			if err := models.Posts.Tags.Attach(ctx, p, fake.Pick(f, tagIDs...)); err != nil {
				return err
			}
			if _, err := factories.Comment().State(func(c *models.Comment) { c.PostID = p.ID }).CreateMany(ctx, f.Int(0, 3)); err != nil {
				return err
			}
		}
	}
	return nil
}
