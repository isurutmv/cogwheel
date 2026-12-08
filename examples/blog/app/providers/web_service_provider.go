package providers

import (
	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/crypt"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/http/middleware"
	"github.com/isurutmv/cogwheel/i18n"
	"github.com/isurutmv/cogwheel/redis"
	"github.com/isurutmv/cogwheel/session"
	"github.com/isurutmv/cogwheel/validation"
	"github.com/isurutmv/cogwheel/view"

	blog "github.com/isurutmv/cogwheel/examples/blog"
	"github.com/isurutmv/cogwheel/examples/blog/config"
)

// WebServiceProvider sets up what server-rendered pages need: views,
// translations, sessions and CSRF protection on the web routes.
type WebServiceProvider struct{}

// Register builds the services and adds the web middleware.
func (p *WebServiceProvider) Register(app *foundation.Application) error {
	cfg := app.Config()
	local := app.IsLocal()

	// Encryption with APP_KEY (the cookie session driver uses it).
	var enc *crypt.Encrypter
	if cfg.Key != "" {
		var err error
		if enc, err = crypt.FromAppKey(cfg.Key, env.Strings("APP_PREVIOUS_KEYS", nil)...); err != nil {
			return err
		}
		container.Instance(app.Container(), enc)
	}

	// Translations from resources/lang; validation messages use them too.
	lang, err := i18n.New(i18n.Config{
		FS:       blog.Lang(),
		Default:  env.String("APP_LOCALE", "en"),
		Fallback: env.String("APP_FALLBACK_LOCALE", "en"),
		Reload:   local,
	})
	if err != nil {
		return err
	}
	validation.UseTranslator(lang.ValidationTranslator())
	container.Instance(app.Container(), lang)

	// Sessions.
	sc := config.Session()
	if sc.Files == "" {
		sc.Files = app.StoragePath("framework", "sessions")
	}
	sessions, err := session.NewManager(sc,
		session.WithEncrypter(enc),
		session.WithDatabase(func() (*database.DB, error) {
			return container.MustMake[*database.Manager](app.Container()).Connection("")
		}),
		session.WithRedis(func() (*redis.Client, error) {
			return container.MustMake[*redis.Manager](app.Container()).Connection("")
		}),
	)
	if err != nil {
		return err
	}
	container.Instance(app.Container(), sessions)

	// Views from resources/views (read from disk, and re-read on change, locally).
	views, err := view.New(view.Config{
		FS:            blog.Views(),
		Public:        blog.Public(),
		Router:        app.Router(),
		Reload:        local,
		BaseURL:       cfg.URL,
		ViteDevServer: env.String("VITE_DEV_SERVER_URL", ""),
	})
	if err != nil {
		return err
	}
	views.Share("appName", cfg.Name)
	views.Composer(lang.ViewComposer())
	app.Router().SetRenderer(views)
	container.Instance(app.Container(), views)

	// HTML forms can send PUT, PATCH and DELETE with a _method field.
	app.Router().Pre(middleware.MethodOverride())
	// Web routes get a session, CSRF protection and the visitor's locale.
	app.UseWeb(
		sessions.Middleware(),
		session.CSRF(session.CSRFConfig{Secure: sc.Secure}),
		lang.Middleware(),
	)
	return nil
}
