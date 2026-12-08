package providers

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/cache"
	"github.com/isurutmv/cogwheel/console"
	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/crypt"
	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/mail"
	"github.com/isurutmv/cogwheel/notify"
	"github.com/isurutmv/cogwheel/queue"
	"github.com/isurutmv/cogwheel/ratelimit"
	"github.com/isurutmv/cogwheel/redis"
	"github.com/isurutmv/cogwheel/signedurl"
	"github.com/isurutmv/cogwheel/storage"
	"github.com/isurutmv/cogwheel/view"

	"github.com/isurutmv/cogwheel/examples/blog/app/jobs"
	"github.com/isurutmv/cogwheel/examples/blog/app/notifications"
	"github.com/isurutmv/cogwheel/examples/blog/config"
)

// InfrastructureServiceProvider sets up Redis, the cache, queues, mail, file
// storage and notifications from config/, and adds the cache:* and queue:*
// commands. Nothing connects until it is used.
type InfrastructureServiceProvider struct {
	once   sync.Once
	redis  *redis.Manager
	cache  *cache.Manager
	queue  *queue.Manager
	mailer *mail.Manager
	files  *storage.Manager
}

// setup builds the managers once; the console asks for commands before the
// app registers its providers.
func (p *InfrastructureServiceProvider) setup(app *foundation.Application) {
	p.once.Do(func() {
		db := func(name string) (*database.DB, error) {
			return container.MustMake[*database.Manager](app.Container()).Connection(name)
		}
		// Relative paths in config/ are relative to the project, wherever the
		// binary is started from.
		abs := func(path string) string {
			if path == "" || filepath.IsAbs(path) {
				return path
			}
			return filepath.Join(app.BasePath(), path)
		}
		cacheCfg := config.Cache()
		for name, sc := range cacheCfg.Stores {
			sc.Path = abs(sc.Path)
			cacheCfg.Stores[name] = sc
		}
		mailCfg := config.Mail()
		for name, mc := range mailCfg.Mailers {
			mc.Path = abs(mc.Path)
			mailCfg.Mailers[name] = mc
		}
		filesCfg := config.Filesystems()
		for name, dc := range filesCfg.Disks {
			dc.Root = abs(dc.Root)
			filesCfg.Disks[name] = dc
		}

		p.redis = redis.NewManager(config.Redis())
		p.cache = cache.NewManager(cacheCfg, cache.WithDatabase(db), cache.WithRedis(p.redis.Connection))
		p.queue = queue.NewManager(config.Queue(), queue.WithDatabase(db), queue.WithRedis(p.redis.Connection))
		p.mailer = mail.NewManager(mailCfg, mail.WithRenderer(lazyViews{app}))
		p.files = storage.NewManager(filesCfg, storage.WithTemporaryURLs(
			func(disk, path string, expires time.Time) (string, error) {
				enc, err := container.Make[*crypt.Encrypter](app.Container())
				if err != nil {
					return "", err
				}
				return signedurl.New(enc).Sign("/storage-temp/"+disk+"/"+path, expires)
			}))
	})
}

// Register binds the managers and makes them the packages' defaults.
func (p *InfrastructureServiceProvider) Register(app *foundation.Application) error {
	p.setup(app)
	c := app.Container()
	container.Instance(c, p.redis)
	app.OnShutdown(func(context.Context) error { return p.redis.Close() })

	// Cache: cache.Remember, cache.Put, cache.NewLock...
	repo, err := p.cache.Store("")
	if err != nil {
		return err
	}
	cache.Use(repo)
	container.Instance(c, p.cache)

	// Queues: queue.Dispatch. Workers run the jobs listed in app/jobs/jobs.go.
	queue.Register(jobs.All()...)
	queue.Use(p.queue)
	container.Instance(c, p.queue)

	// Mail: mail.Send, mail.Queue. Locally, sent mail is listed at /_cogwheel/mail.
	mail.Use(p.mailer)
	container.Instance(c, p.mailer)
	if app.IsLocal() {
		mail.PreviewRoutes(app.Router(), "/_cogwheel/mail", app.StoragePath("framework", "mail"))
	}

	// Notifications: notify.Send, for the types listed in app/notifications.
	notify.Register(notifications.All()...)
	notify.Use(notify.NewManager(notify.WithDatabase(func() (*database.DB, error) {
		return container.MustMake[*database.Manager](c).Connection("")
	}, "notifications")))

	// File storage: storage.Disk("public")... The public disk is served at
	// /storage; local disks' temporary URLs at /storage-temp.
	storage.Use(p.files)
	container.Instance(c, p.files)
	app.Router().StaticFS("/storage", os.DirFS(app.StoragePath("app", "public")))
	app.Router().Middleware(validSignature(c)).
		Get("/storage-temp/{disk}/{path...}", storage.TemporaryHandler(p.files))

	// Rate limits shared by every server when RATE_LIMIT_STORE=redis.
	if env.String("RATE_LIMIT_STORE", "memory") == "redis" {
		ratelimit.Use(ratelimit.New(ratelimit.NewRedisStore(func() (*redis.Client, error) {
			return p.redis.Connection("")
		})))
	}
	return nil
}

// Commands adds cache:clear, cache:forget and the queue:* commands.
func (p *InfrastructureServiceProvider) Commands(app *foundation.Application) []console.Command {
	p.setup(app)
	return append(cache.Commands(p.cache), queue.Commands(p.queue)...)
}

// lazyViews renders email templates with the view engine, which
// WebServiceProvider registers after this provider.
type lazyViews struct{ app *foundation.Application }

func (v lazyViews) String(name string, data any) (string, error) {
	views, err := container.Make[*view.Engine](v.app.Container())
	if err != nil {
		return "", err
	}
	return views.String(name, data)
}

// validSignature rejects URLs not signed with APP_KEY.
func validSignature(c *container.Container) http.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(ctx *http.Context) error {
			enc, err := container.Make[*crypt.Encrypter](c)
			if err != nil || !signedurl.New(enc).Valid(ctx.Request()) {
				return signedurl.ErrInvalidSignature
			}
			return next(ctx)
		}
	}
}
