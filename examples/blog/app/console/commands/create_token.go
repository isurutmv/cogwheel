package commands

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/database"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
)

// CreateToken issues an API token for a user:
//
//	./app token:create demo@example.com --ability=posts:write
type CreateToken struct{}

// Signature declares the command name, arguments and options.
func (*CreateToken) Signature() string {
	return `token:create
		{email : The user's email address}
		{--name=cli : A name to recognize the token by}
		{--ability=* : An ability the token grants (repeatable; default: all)}
		{--days=0 : Days until the token expires (0: never)}`
}

// Description is shown in `./app list`.
func (*CreateToken) Description() string { return "Create an API token for a user" }

// Handle runs the command.
func (*CreateToken) Handle(c *console.Context) error {
	user, err := models.Users.Where(models.Users.Email.Eq(strings.ToLower(c.Argument("email")))).First(c.Context())
	if errors.Is(err, database.ErrNotFound) {
		return fmt.Errorf("no user has the email address %q", c.Argument("email"))
	}
	if err != nil {
		return err
	}
	abilities := c.Options("ability")
	if len(abilities) == 0 {
		abilities = []string{"*"}
	}
	var expires time.Time
	if days := c.OptionInt("days", 0); days > 0 {
		expires = time.Now().AddDate(0, 0, days)
	}
	plain, _, err := auth.Default().CreateToken(c.Context(), user, c.Option("name"), abilities, expires)
	if err != nil {
		return err
	}
	c.Success("Token for %s (abilities: %s). It is shown only once:", user.Email, strings.Join(abilities, ", "))
	c.Println("")
	c.Println("  %s", plain)
	c.Println("")
	return nil
}
