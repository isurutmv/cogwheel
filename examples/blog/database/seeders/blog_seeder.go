package seeders

import (
	"context"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/fake"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
	"github.com/isurutmv/cogwheel/examples/blog/database/factories"
)

// BlogSeeder creates authors (one you can log in as), tagged posts and comments.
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
	// A known account to log in with, an administrator: demo@example.com / password.
	demo, err := factories.User().State(func(u *models.User) {
		u.Name, u.Email, u.IsAdmin = "Demo Author", "demo@example.com", true
	}).Create(ctx)
	if err != nil {
		return err
	}
	others, err := factories.User().CreateMany(ctx, 2)
	if err != nil {
		return err
	}
	users := append([]*models.User{demo}, others...)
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
