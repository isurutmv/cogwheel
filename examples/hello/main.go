// Command hello is a small Cogwheel application showing the Phase 1 features:
// configuration from .env, a service provider, web and API routes, groups,
// middleware, a resource controller, request binding and error handling.
//
//	go run ./examples/hello
//	curl localhost:8000/api/posts
package main

import (
	"log/slog"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/isurutmv/cogwheel/container"
	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/foundation"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/http/middleware"
)

func main() {
	_ = env.Load() // optional .env file

	app := foundation.New(foundation.Config{
		Name:   env.String("APP_NAME", "Hello Cogwheel"),
		Env:    env.String("APP_ENV", "local"),
		Debug:  env.Bool("APP_DEBUG", true),
		Server: foundation.ServerConfig{Addr: env.String("APP_ADDR", ":8000")},
	}).
		WithProviders(&PostServiceProvider{}).
		WithMiddleware(middleware.SecureHeaders(), middleware.Gzip())
	app.WithRouting(foundation.Routing{Web: webRoutes, API: apiRoutes(app)})

	if err := app.Run(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

// ---- Routes -----------------------------------------------------------------

func webRoutes(r *http.Router) {
	r.Get("/", func(c *http.Context) error {
		posts, _ := c.URL("posts.index")
		return c.HTML(http.StatusOK, `<!doctype html><title>Cogwheel</title>
<style>body{font:16px system-ui;max-width:640px;margin:80px auto;color:#1f2937}code{background:#f3f4f6;padding:2px 6px;border-radius:4px}</style>
<h1>Cogwheel is running</h1>
<p>Try <code>GET <a href="`+posts+`">`+posts+`</a></code>, <a href="/hello/Ada">/hello/Ada</a>,
or <a href="/boom">/boom</a> to see the debug error page.</p>`)
	}).Name("home")

	r.Get("/hello/{name}", func(c *http.Context) error {
		return c.String(http.StatusOK, "Hello, "+c.Param("name")+"!")
	})

	r.Get("/boom", func(c *http.Context) error {
		var posts map[int]*Post
		posts[1].Title = "this will panic" // nil map: see the debug page
		return nil
	})
}

// apiRoutes runs at boot, after providers have registered their services, so it
// can resolve dependencies from the container and inject them into controllers.
func apiRoutes(app *foundation.Application) func(r *http.Router) {
	return func(r *http.Router) {
		posts := &PostController{store: container.MustMake[*PostStore](app.Container())}
		r.Middleware(middleware.Timeout(5*time.Second)).Group("/", func(r *http.Router) {
			r.APIResource("posts", posts)
		})
		r.Get("/health", func(c *http.Context) error {
			return c.JSON(http.StatusOK, http.Map{"status": "ok", "time": time.Now().UTC()})
		})
	}
}

// ---- A service and its provider ----------------------------------------------

type Post struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

// PostStore is an in-memory store; Phase 3 replaces this with the ORM.
type PostStore struct {
	mu     sync.RWMutex
	nextID int
	posts  []Post
}

var errPostNotFound = http.NewError(http.StatusNotFound, "Post not found.")

func (s *PostStore) All() []Post {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.posts)
}

func (s *PostStore) Find(id int) (Post, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.posts {
		if p.ID == id {
			return p, nil
		}
	}
	return Post{}, errPostNotFound
}

func (s *PostStore) Create(p Post) Post {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	p.ID = s.nextID
	s.posts = append(s.posts, p)
	return p
}

func (s *PostStore) Update(p Post) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.posts {
		if s.posts[i].ID == p.ID {
			s.posts[i] = p
			return nil
		}
	}
	return errPostNotFound
}

func (s *PostStore) Delete(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.posts {
		if s.posts[i].ID == id {
			s.posts = slices.Delete(s.posts, i, i+1)
			return nil
		}
	}
	return errPostNotFound
}

// PostServiceProvider binds the store and seeds it.
type PostServiceProvider struct{}

func (PostServiceProvider) Register(app *foundation.Application) error {
	container.Singleton(app.Container(), func(*container.Container) (*PostStore, error) {
		s := &PostStore{}
		s.Create(Post{Title: "Hello Cogwheel", Body: "Laravel ergonomics, Go speed."})
		return s, nil
	})
	return nil
}

// ---- Controller ----------------------------------------------------------------

type PostController struct {
	store *PostStore
}

type PostInput struct {
	Title string `json:"title" form:"title"`
	Body  string `json:"body" form:"body"`
}

func (pc *PostController) Index(c *http.Context) error {
	return c.JSON(http.StatusOK, http.Map{"data": pc.store.All()})
}

func (pc *PostController) Show(c *http.Context) error {
	id, err := c.ParamInt("post")
	if err != nil {
		return err
	}
	post, err := pc.store.Find(id)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, http.Map{"data": post})
}

func (pc *PostController) Store(c *http.Context) error {
	var in PostInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.Title == "" {
		return http.NewError(http.StatusUnprocessableEntity, "The title field is required.")
	}
	post := pc.store.Create(Post{Title: in.Title, Body: in.Body})
	c.SetHeader("Location", "/api/posts/"+strconv.Itoa(post.ID))
	return c.JSON(http.StatusCreated, http.Map{"data": post})
}

func (pc *PostController) Update(c *http.Context) error {
	id, err := c.ParamInt("post")
	if err != nil {
		return err
	}
	post, err := pc.store.Find(id)
	if err != nil {
		return err
	}
	var in PostInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.Title != "" {
		post.Title = in.Title
	}
	if in.Body != "" {
		post.Body = in.Body
	}
	if err := pc.store.Update(post); err != nil {
		return err
	}
	return c.JSON(http.StatusOK, http.Map{"data": post})
}

func (pc *PostController) Destroy(c *http.Context) error {
	id, err := c.ParamInt("post")
	if err != nil {
		return err
	}
	if err := pc.store.Delete(id); err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}
