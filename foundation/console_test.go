package foundation_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/isurutmv/torque/console"
	"github.com/isurutmv/torque/container"
	"github.com/isurutmv/torque/foundation"
	"github.com/isurutmv/torque/http"
)

type postController struct{}

func (postController) Index(c *http.Context) error { return nil }
func (postController) Show(c *http.Context) error  { return nil }

func consoleApp(t *testing.T) *foundation.Application {
	t.Helper()
	cfg := quietConfig()
	cfg.BasePath = t.TempDir()
	return foundation.New(cfg).WithRouting(foundation.Routing{
		Web: func(r *http.Router) {
			r.Get("/", func(c *http.Context) error { return nil }).Name("home")
			r.Resource("posts", postController{})
		},
		API: func(r *http.Router) {
			r.Post("/users", func(c *http.Context) error { return nil })
		},
	})
}

func execute(app *foundation.Application, stdin string, args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	con := app.Console()
	con.SetIO(strings.NewReader(stdin), &out, &errOut)
	code := con.Run(context.Background(), args)
	return code, out.String(), errOut.String()
}

func TestRouteList(t *testing.T) {
	code, out, errOut := execute(consoleApp(t), "", "route:list")
	if code != 0 {
		t.Fatalf("code %d: %s", code, errOut)
	}
	for _, want := range []string{
		"GET|HEAD", "posts/{post}", "posts.show", "foundation_test.postController.Show",
		"POST", "/api/users", "closure", "home", "Showing [4] routes",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("route:list missing %q:\n%s", want, out)
		}
	}

	_, out, _ = execute(consoleApp(t), "", "route:list", "--method=post", "--json")
	var routes []http.RouteInfo
	if err := json.Unmarshal([]byte(out), &routes); err != nil || len(routes) != 1 || routes[0].Pattern != "/api/users" {
		t.Fatalf("filtered JSON: %v %s", err, out)
	}
}

func TestAbout(t *testing.T) {
	_, out, _ := execute(consoleApp(t), "", "about")
	for _, want := range []string{"Application Name", "TestApp", "Torque Version", foundation.Version, "Routes", "MISSING"} {
		if !strings.Contains(out, want) {
			t.Errorf("about missing %q:\n%s", want, out)
		}
	}
	_, out, _ = execute(consoleApp(t), "", "about", "--json")
	var info map[string]map[string]string
	if err := json.Unmarshal([]byte(out), &info); err != nil || info["application"]["Routes"] != "4" {
		t.Fatalf("about --json: %v %s", err, out)
	}
}

func TestKeyGenerate(t *testing.T) {
	app := consoleApp(t)
	envPath := app.BasePath(".env")
	t.Cleanup(func() { os.Unsetenv("APP_KEY") })

	if code, _, errOut := execute(app, "", "key:generate"); code != 1 || !strings.Contains(errOut, ".env.example") {
		t.Fatalf("missing .env should fail helpfully: %d %s", code, errOut)
	}

	os.WriteFile(envPath, []byte("APP_NAME=Test\nAPP_KEY=\nAPP_DEBUG=true\n"), 0o600)
	if code, _, errOut := execute(app, "", "key:generate"); code != 0 {
		t.Fatalf("code %d: %s", code, errOut)
	}
	data, _ := os.ReadFile(envPath)
	lines := strings.Split(string(data), "\n")
	if lines[0] != "APP_NAME=Test" || !strings.HasPrefix(lines[1], "APP_KEY=base64:") || len(lines[1]) != len("APP_KEY=base64:")+44 || lines[2] != "APP_DEBUG=true" {
		t.Fatalf(".env after key:generate:\n%s", data)
	}
	first := lines[1]

	// An existing key is kept unless the user confirms or passes --force.
	execute(app, "no\n", "key:generate")
	if data, _ := os.ReadFile(envPath); !strings.Contains(string(data), first) {
		t.Fatal("existing key was replaced without confirmation")
	}
	execute(app, "", "key:generate", "--force")
	if data, _ := os.ReadFile(envPath); strings.Contains(string(data), first) {
		t.Fatal("--force should replace the key")
	}

	_, out, _ := execute(app, "", "key:generate", "--show")
	if !strings.HasPrefix(strings.TrimSpace(out), "base64:") {
		t.Fatalf("--show: %q", out)
	}
	if fi, _ := os.Stat(app.BasePath(".env")); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf(".env should not be world-readable, mode %v", fi.Mode().Perm())
	}
}

type greetCommand struct{}

func (greetCommand) Signature() string   { return "app:greet {name}" }
func (greetCommand) Description() string { return "Greet someone" }
func (greetCommand) Handle(c *console.Context) error {
	g := container.MustMake[*greeter](c.Container()) // provider-registered service
	c.Println("%s, %s", g.greeting, c.Argument("name"))
	return nil
}

func TestUserCommandsBootTheApp(t *testing.T) {
	app := foundation.New(quietConfig()).WithProviders(greeterProvider{}).WithCommands(greetCommand{})
	code, out, errOut := execute(app, "", "app:greet", "Ada")
	if code != 0 || strings.TrimSpace(out) != "hello from the container, Ada" {
		t.Fatalf("code %d out %q err %q", code, out, errOut)
	}
	_, list, _ := execute(foundation.New(quietConfig()).WithCommands(greetCommand{}), "")
	for _, want := range []string{"serve", "about", "route:list", "key:generate", "app:greet"} {
		if !strings.Contains(list, want) {
			t.Errorf("list missing %q", want)
		}
	}
}
