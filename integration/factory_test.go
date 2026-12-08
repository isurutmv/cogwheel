package integration

import (
	"context"
	"testing"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/factory"
	"github.com/isurutmv/cogwheel/fake"
	"github.com/isurutmv/cogwheel/integration/models"
)

func userFactory() *factory.Factory[models.User] {
	return factory.New(models.Users.Table, func(f *fake.Faker) models.User {
		return models.User{Name: f.Name(), Email: f.Unique(f.Email), Active: true}
	})
}

func TestFactories(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		ormSetup(t, ctx, db)
		users, err := userFactory().
			Sequence(func(u *models.User) { u.Votes = 1 }, func(u *models.User) { u.Votes = 2 }).
			AfterCreating(func(ctx context.Context, u *models.User) error {
				_, err := models.Users.Posts.Create(ctx, u, models.Post{Title: "By " + u.Name})
				return err
			}).
			CreateMany(ctx, 4)
		must(t, err)
		if len(users) != 4 || users[0].Votes != 1 || users[1].Votes != 2 || users[2].Votes != 1 {
			t.Errorf("sequence votes: %d %d %d", users[0].Votes, users[1].Votes, users[2].Votes)
		}
		posts, _ := models.Posts.Count(ctx)
		if posts != 4 {
			t.Errorf("AfterCreating made %d posts", posts)
		}
		admin := userFactory().State(func(u *models.User) { u.Active = false; u.Name = "Admin" }).MustCreate(ctx)
		if admin.Name != "Admin" || admin.Active || admin.ID == 0 {
			t.Errorf("state = %+v", admin)
		}
		made := userFactory().MakeMany(3)
		if len(made) != 3 || made[0].ID != 0 {
			t.Errorf("MakeMany should not save: %+v", made[0])
		}
		n, _ := models.Users.Count(ctx)
		if n != 5 {
			t.Errorf("users = %d", n)
		}
	})
}
