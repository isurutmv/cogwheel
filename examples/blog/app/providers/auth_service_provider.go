package providers

import (
	"context"

	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/authz"
	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/crypt"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/hash"
	"github.com/isurutmv/cogwheel/mail"
	"github.com/isurutmv/cogwheel/view"

	"github.com/isurutmv/cogwheel/examples/blog/app/models"
	"github.com/isurutmv/cogwheel/examples/blog/app/policies"
	"github.com/isurutmv/cogwheel/examples/blog/config"
)

// AuthServiceProvider sets up password hashing, authentication (sessions, API
// tokens, JWTs) and authorization policies.
type AuthServiceProvider struct{}

// Register builds the hasher and the auth manager.
func (p *AuthServiceProvider) Register(app *foundation.Application) error {
	hasher, err := hash.New(config.Hashing())
	if err != nil {
		return err
	}
	hash.Use(hasher)

	cfg := config.Auth()
	enc, _ := container.Make[*crypt.Encrypter](app.Container()) // nil without APP_KEY
	m, err := auth.NewManager(auth.Options{
		Provider:         auth.ORM(models.Users.Table),
		Hasher:           hasher,
		Encrypter:        enc,
		Router:           app.Router(),
		BaseURL:          app.Config().URL,
		SecureCookies:    config.Session().Secure,
		RememberLifetime: cfg.RememberLifetime,
		ResetExpiry:      cfg.PasswordResetExpiry,
		ResetThrottle:    cfg.PasswordResetThrottle,
		VerifyExpiry:     cfg.VerificationExpiry,
		JWTTTL:           cfg.JWTTTL,
		Issuer:           app.Config().URL,
		Notifier:         authMail{},
	})
	if err != nil {
		return err
	}
	auth.Use(m)
	container.Instance(app.Container(), m)

	// .auth in templates: {{if .auth.Check}}, {{.auth.User.Name}}, {{.auth.Can "update" .post}}.
	if views, err := container.Make[*view.Engine](app.Container()); err == nil {
		views.Composer(auth.ViewComposer())
	}
	return nil
}

// Boot registers gates and policies. `cogwheel make:policy` adds policies here.
//
//	authz.Define("view-reports", func(ctx context.Context, user *models.User) bool { ... })
func (p *AuthServiceProvider) Boot(app *foundation.Application) error {
	// Administrators use /admin, and may do anything the policies allow authors.
	authz.Define("admin", func(ctx context.Context, user *models.User) bool { return user.IsAdmin })
	authz.Before(func(ctx context.Context, u auth.Authenticatable, ability string, args ...any) authz.Result {
		if user, ok := u.(*models.User); ok && user.IsAdmin {
			return authz.Allow
		}
		return authz.Next
	})
	authz.Policy[*models.Post](policies.PostPolicy{})
	// cogwheel:policies
	return nil
}

// authMail emails password reset and verification links, rendered from
// resources/views/emails.
type authMail struct{}

func (authMail) send(ctx context.Context, u auth.Authenticatable, subject, view, link string) error {
	user, _ := u.(*models.User)
	if user == nil {
		return nil
	}
	return mail.Send(ctx, &mail.Message{
		To:      []mail.Address{mail.Addr(user.Email, user.Name)},
		Subject: subject,
		View:    view,
		Data:    map[string]any{"user": user, "link": link},
	})
}

func (m authMail) PasswordResetLink(ctx context.Context, u auth.Authenticatable, link string) error {
	return m.send(ctx, u, "Reset your password", "emails/reset-password", link)
}

func (m authMail) VerificationLink(ctx context.Context, u auth.Authenticatable, link string) error {
	return m.send(ctx, u, "Verify your email address", "emails/verify-email", link)
}
