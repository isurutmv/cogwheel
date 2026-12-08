package commands

import (
	"errors"
	"fmt"
	"strings"

	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/database"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
)

// MakeAdmin gives a user the run of /admin:
//
//	./app blog:make-admin demo@example.com
//	./app blog:make-admin demo@example.com --revoke
type MakeAdmin struct{}

// Signature declares the command name, arguments and options.
func (*MakeAdmin) Signature() string {
	return `blog:make-admin
		{email : The user's email address}
		{--revoke : Take the rights away instead}`
}

// Description is shown in `./app list`.
func (*MakeAdmin) Description() string { return "Make a user an administrator" }

// Handle runs the command.
func (*MakeAdmin) Handle(c *console.Context) error {
	email := strings.ToLower(c.Argument("email"))
	user, err := models.Users.Where(models.Users.Email.Eq(email)).First(c.Context())
	if errors.Is(err, database.ErrNotFound) {
		return fmt.Errorf("no user has the email address %q", email)
	}
	if err != nil {
		return err
	}
	user.IsAdmin = !c.Flag("revoke")
	if err := models.Users.Save(c.Context(), user, models.Users.IsAdmin); err != nil {
		return err
	}
	if user.IsAdmin {
		c.Success("%s is an administrator now.", user.Email)
	} else {
		c.Success("%s is no longer an administrator.", user.Email)
	}
	return nil
}
