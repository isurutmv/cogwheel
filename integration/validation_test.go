package integration

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/validation"
)

type registerUser struct {
	Name  string `json:"name" validate:"required"`
	Email string `json:"email" validate:"required|email|unique:users,email"`
}

type updateUser struct {
	ID    int64  `json:"id" validate:"required|exists:users,id"`
	Email string `json:"email"`
}

func (u *updateUser) Rules(context.Context) map[string]string {
	return map[string]string{"email": "required|email|unique:users,email," + strconv.FormatInt(u.ID, 10)}
}

func TestValidationAgainstDatabase(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		s := fresh(t, ctx, db)
		createBlog(t, s)
		validation.UsePresenceVerifier(db)
		defer validation.UsePresenceVerifier(nil)
		id, err := db.Table("users").InsertGetID(ctx, database.Map{"name": "Ann", "email": "ann@example.com"})
		must(t, err)

		var verr *validation.Errors
		err = validation.Struct(ctx, &registerUser{Name: "Ann 2", Email: "ann@example.com"})
		if !errors.As(err, &verr) || verr.First("email") != "The email has already been taken." {
			t.Errorf("unique: %v", err)
		}
		must(t, validation.Struct(ctx, &registerUser{Name: "Bob", Email: "bob@example.com"}))

		// Updating a user may keep their own email, but not take someone else's.
		must(t, validation.Struct(ctx, &updateUser{ID: id, Email: "ann@example.com"}))
		other, _ := db.Table("users").InsertGetID(ctx, database.Map{"name": "Cy", "email": "cy@example.com"})
		err = validation.Struct(ctx, &updateUser{ID: other, Email: "ann@example.com"})
		if !errors.As(err, &verr) || !verr.Has("email") {
			t.Errorf("unique with ignore: %v", err)
		}
		err = validation.Struct(ctx, &updateUser{ID: 999, Email: "new@example.com"})
		if !errors.As(err, &verr) || verr.First("id") != "The selected id is invalid." {
			t.Errorf("exists: %v", err)
		}
	})
}
