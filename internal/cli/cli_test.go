package cli

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNames(t *testing.T) {
	cases := []struct{ in, studly, snake, kebab string }{
		{"blog_post", "BlogPost", "blog_post", "blog-post"},
		{"BlogPost", "BlogPost", "blog_post", "blog-post"},
		{"blog-post controller", "BlogPostController", "blog_post_controller", "blog-post-controller"},
		{"HTTPServer", "HttpServer", "http_server", "http-server"},
		{"sendV2Reports", "SendV2Reports", "send_v2_reports", "send-v2-reports"},
	}
	for _, tc := range cases {
		if got := studly(tc.in); got != tc.studly {
			t.Errorf("studly(%q) = %q, want %q", tc.in, got, tc.studly)
		}
		if got := snake(tc.in); got != tc.snake {
			t.Errorf("snake(%q) = %q, want %q", tc.in, got, tc.snake)
		}
		if got := kebab(tc.in); got != tc.kebab {
			t.Errorf("kebab(%q) = %q, want %q", tc.in, got, tc.kebab)
		}
	}
	for in, want := range map[string]string{"post": "posts", "category": "categories", "day": "days", "box": "boxes", "match": "matches"} {
		if got := plural(in); got != want {
			t.Errorf("plural(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"my-blog": "my_blog", "2fa": "app2fa", "go": "goapp", "Blog": "blog", "---": "app"} {
		if got := packageName(in); got != want {
			t.Errorf("packageName(%q) = %q, want %q", in, got, want)
		}
	}
	if res, param := resourceNames("BlogPostController"); res != "blog-posts" || param != "blog_post" {
		t.Errorf("resourceNames = %q, %q", res, param)
	}
	if title("my-blog") != "My Blog" {
		t.Error("title")
	}
	for _, bad := range []string{"", "/abs", "has space", "trailing/", "a//b"} {
		if validModulePath(bad) {
			t.Errorf("validModulePath(%q) should be false", bad)
		}
	}
}

func TestClassifyAndDiff(t *testing.T) {
	t0 := time.Unix(100, 0)
	before := map[string]fileState{"a.go": {t0, 1}, "public/app.css": {t0, 1}, "gone.go": {t0, 1}}
	after := map[string]fileState{"a.go": {t0, 1}, "public/app.css": {t0.Add(time.Second), 1}, "new.md": {t0, 1}}
	if got := strings.Join(diffSnapshots(before, after), ","); got != "gone.go,new.md,public/app.css" {
		t.Fatalf("diff = %s", got)
	}
	cases := []struct {
		changed []string
		onDisk  bool
		want    action
	}{
		{[]string{"routes/web.go"}, true, actionRestart},
		{[]string{".env"}, true, actionRestart},
		{[]string{"go.sum"}, true, actionRestart},
		{[]string{"resources/views/welcome.html"}, true, actionReload},
		{[]string{"public/app.css", "app/x.go"}, true, actionRestart},
		{[]string{"resources/views/welcome.html"}, false, actionRestart}, // embedded outside local
		{[]string{"README.md", ".gitignore"}, true, actionNone},
	}
	for _, tc := range cases {
		if got := classify(tc.changed, tc.onDisk); got != tc.want {
			t.Errorf("classify(%v, %v) = %v, want %v", tc.changed, tc.onDisk, got, tc.want)
		}
	}
}

func TestSnapshotIgnoresNoise(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"main.go", ".env", "x_test.go", "a.go~", ".git/HEAD", "storage/logs/app.log", "node_modules/x/y.js", "public/app.css"} {
		p := filepath.Join(root, filepath.FromSlash(f))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o600)
	}
	var got []string
	for p := range snapshot(root) {
		got = append(got, p)
	}
	sort.Strings(got)
	if strings.Join(got, ",") != ".env,main.go,public/app.css" {
		t.Fatalf("snapshot = %v", got)
	}
}

func TestInjectLiveReload(t *testing.T) {
	cases := map[string]string{
		"<html><body><p>x</p></body></html>": "<html><body><p>x</p>" + liveReloadTag + "</body></html>",
		"<p>fragment</p>":                    "<p>fragment</p>" + liveReloadTag,
		"<BODY>upper</BODY>":                 "<BODY>upper" + liveReloadTag + "</BODY>",
	}
	for in, want := range cases {
		if got := string(injectScript([]byte(in))); got != want {
			t.Errorf("injectScript(%q) = %q", in, got)
		}
	}

	resp := &http.Response{
		Header:  http.Header{"Content-Type": {"text/html; charset=utf-8"}, "Content-Length": {"13"}},
		Body:    io.NopCloser(strings.NewReader("<body></body>")),
		Request: httptest.NewRequest("GET", "/", nil),
	}
	if err := injectLiveReload(resp); err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if resp.Header.Get("Content-Length") != strconv.Itoa(len(body)) || !bytes.Contains(body, []byte(liveReloadScript)) {
		t.Fatalf("headers %v body %q", resp.Header, body)
	}

	json := &http.Response{Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: resp.Request}
	injectLiveReload(json)
	if b, _ := io.ReadAll(json.Body); string(b) != `{}` {
		t.Fatal("non-HTML responses must not be modified")
	}
}

func TestInsertAboveMarker(t *testing.T) {
	file := filepath.Join(t.TempDir(), "providers.go")
	src := "package bootstrap\n\nfunc P() []any {\n\treturn []any{\n\t\t&a{},\n\t\t// cogwheel:providers\n\t}\n}\n"
	os.WriteFile(file, []byte(src), 0o600)

	ok, err := insertAboveMarker(file, "// cogwheel:providers", "&b{},")
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	insertAboveMarker(file, "// cogwheel:providers", "&b{},") // idempotent
	got, _ := os.ReadFile(file)
	want := "package bootstrap\n\nfunc P() []any {\n\treturn []any{\n\t\t&a{},\n\t\t&b{},\n\t\t// cogwheel:providers\n\t}\n}\n"
	if string(got) != want {
		t.Fatalf("got:\n%s", got)
	}
	if ok, _ := insertAboveMarker(file, "// missing", "x"); ok {
		t.Fatal("missing marker should report false")
	}
}

// run invokes the CLI in-process, capturing output.
func runCLI(t *testing.T, ctx context.Context, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	app := newApp()
	app.SetIO(strings.NewReader(""), &out, &out)
	code := app.Run(ctx, append(args, "--no-ansi"))
	return code, out.String()
}

func goCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// TestEndToEnd creates a project, generates code, compiles it, runs its commands,
// serves it, and drives the dev server through a code change and a broken build.
func TestEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test compiles a generated project")
	}
	framework := frameworkSourceRoot()
	if framework == "" {
		t.Skip("framework source not available")
	}
	ctx := context.Background()
	parent := t.TempDir()
	t.Chdir(parent)

	// cogwheel new
	code, out := runCLI(t, ctx, "new", "my-shop", "--module=example.com/my-shop", "--framework="+framework, "--no-git")
	if code != 0 {
		t.Fatalf("new failed (%d):\n%s", code, out)
	}
	dir := filepath.Join(parent, "my-shop")
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if !strings.Contains(string(env), "APP_KEY=base64:") || !strings.Contains(string(env), `APP_NAME="My Shop"`) {
		t.Fatalf(".env:\n%s", env)
	}
	if code, out := runCLI(t, ctx, "new", "my-shop"); code == 0 || !strings.Contains(out, "not empty") {
		t.Fatalf("creating over a non-empty dir should fail: %s", out)
	}

	// make:*
	t.Chdir(dir)
	for _, args := range [][]string{
		{"make:controller", "Product", "--resource"},
		{"make:controller", "Admin/Order", "--api"},
		{"make:controller", "Plain"},
		{"make:middleware", "EnsureTokenIsValid"},
		{"make:request", "StoreProduct"},
		{"make:provider", "Billing"},
		{"make:command", "SendReports"},
		{"make:model", "Product", "--migration", "--factory", "--seeder"},
		{"make:migration", "add_sku_to_products_table"},
		{"make:view", "products.index"},
		{"make:view", "badge", "--component"},
		{"make:session-table"},
		{"make:policy", "Product"},
		{"make:auth"},
		{"make:job", "SendReceipt"},
		{"make:event", "OrderPlaced"},
		{"make:listener", "EmailReceipt", "--event=OrderPlaced", "--queued"},
		{"make:listener", "AuditOrder", "--event=OrderPlaced"},
		{"make:notification", "OrderShipped"},
		{"make:docker"},
		{"make:systemd", "--user=deploy", "--dir=/srv/shop"},
		{"make:test", "ProductTest"},
		{"make:test", "Pricing", "--unit"},
	} {
		if code, out := runCLI(t, ctx, args...); code != 0 {
			t.Fatalf("%v failed:\n%s", args, out)
		}
	}
	if code, _ := runCLI(t, ctx, "make:provider", "Nested/Thing"); code == 0 {
		t.Fatal("providers cannot be nested")
	}
	if code, _ := runCLI(t, ctx, "make:migration", "add_sku_to_products_table"); code == 0 {
		t.Fatal("duplicate migration names must be rejected")
	}
	for _, f := range []string{"app/models/product_gen.go", "database/factories/product_factory.go", "database/seeders/product_seeder.go",
		"resources/views/products/index.html", "resources/views/components/badge.html"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("make:model didn't create %s", f)
		}
	}
	if df, _ := os.ReadFile(filepath.Join(dir, "Dockerfile")); !strings.Contains(string(df), "distroless") || !strings.Contains(string(df), "./cmd/app") {
		t.Errorf("Dockerfile:\n%s", df)
	}
	if unit, _ := os.ReadFile(filepath.Join(dir, "deploy", "systemd", "my-shop.service")); !strings.Contains(string(unit), "ExecStart=/srv/shop/app serve") ||
		!strings.Contains(string(unit), "User=deploy") || !strings.Contains(string(unit), "ExecReload=/bin/kill -HUP $MAINPID") {
		t.Errorf("unit:\n%s", unit)
	}
	migs, _ := os.ReadFile(filepath.Join(dir, "database", "migrations", "migrations.go"))
	if !strings.Contains(string(migs), "_create_products_table\", Migration: CreateProductsTable{}}") ||
		!strings.Contains(string(migs), "Migration: AddSkuToProductsTable{}") {
		t.Errorf("migrations not registered:\n%s", migs)
	}
	// Give the model a column; the build below regenerates its typed code.
	model := filepath.Join(dir, "app", "models", "product.go")
	msrc, _ := os.ReadFile(model)
	os.WriteFile(model, bytes.Replace(msrc, []byte("orm.Model\n"), []byte("orm.Model\n\tName string `json:\"name\"`\n"), 1), 0o644)
	routes := filepath.Join(dir, "routes", "web.go")
	src, _ := os.ReadFile(routes)
	src = bytes.Replace(src, []byte(`.Name("home")`), []byte(`.Name("home")
	r.Resource("products", &controllers.ProductController{})`), 1)
	os.WriteFile(routes, src, 0o644)

	goCmd(t, dir, "vet", "./...")
	// The skeleton's example tests, make:test's and make:auth's (registration,
	// verification, login, throttling, resets).
	testOut := goCmd(t, dir, "test", "-count=1", "-v", "./...")
	for _, want := range []string{"TestTheHomePageLoads", "TestProduct", "TestPricing", "TestPasswordReset"} {
		if !strings.Contains(testOut, "--- PASS: "+want) {
			t.Errorf("go test ./... didn't pass %s:\n%s", want, testOut)
		}
	}
	if src, _ := os.ReadFile(filepath.Join(dir, "app", "providers", "auth_service_provider.go")); !strings.Contains(string(src), "authz.Policy[*models.Product](policies.ProductPolicy{})") {
		t.Errorf("make:policy didn't register the policy:\n%s", src)
	}

	// build and run the binary's own commands
	if code, out := runCLI(t, ctx, "build"); code != 0 {
		t.Fatalf("build failed:\n%s", out)
	}
	bin := filepath.Join(dir, "bin", "my-shop")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	runBin := func(args ...string) string {
		cmd := exec.Command(bin, append(args, "--no-ansi")...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	list := runBin("route:list")
	for _, want := range []string{"products.show", "(*controllers.ProductController).Show", "/api/health"} {
		if !strings.Contains(list, want) {
			t.Errorf("route:list missing %q:\n%s", want, list)
		}
	}
	if out := runBin("app:send-reports"); !strings.Contains(out, "ran successfully") {
		t.Errorf("generated command: %s", out)
	}
	if out := runBin("list"); !strings.Contains(out, "inspire") || !strings.Contains(out, "app:send-reports") || !strings.Contains(out, "migrate:fresh") {
		t.Errorf("list: %s", out)
	}
	if gen, _ := os.ReadFile(filepath.Join(dir, "app", "models", "product_gen.go")); !strings.Contains(string(gen), `orm.NewStringColumn("products", "name")`) {
		t.Errorf("build didn't regenerate model code:\n%s", gen)
	}

	// Database: the default SQLite connection migrates and seeds.
	if out := runBin("migrate", "--seed"); !strings.Contains(out, "create_users_table") || !strings.Contains(out, "DatabaseSeeder") {
		t.Errorf("migrate --seed: %s", out)
	}
	if out := runBin("migrate:status"); strings.Count(out, "Ran") != 8 {
		t.Errorf("migrate:status: %s", out)
	}
	if out := runBin("db:show", "--counts"); !strings.Contains(out, "users") || !strings.Contains(out, "10") {
		t.Errorf("db:show: %s", out)
	}
	if out := runBin("queue:work", "--stop-when-empty"); !strings.Contains(out, "Worker stopped") {
		t.Errorf("queue:work: %s", out)
	}
	if out := runBin("schedule:list"); !strings.Contains(out, "No tasks are scheduled") {
		t.Errorf("schedule:list: %s", out)
	}
	if out := runBin("migrate:rollback"); !strings.Contains(out, "add_sku_to_products_table") {
		t.Errorf("migrate:rollback: %s", out)
	}

	// cogwheel dev: serves, injects live reload, rebuilds on change, shows build errors.
	addr := freeAddr(t)
	devCtx, cancel := context.WithCancel(ctx)
	devDone := make(chan string, 1)
	go func() {
		_, out := runCLI(t, devCtx, "dev", "--addr="+addr, "--interval=100ms")
		devDone <- out
	}()
	defer func() {
		cancel()
		select {
		case <-devDone:
		case <-time.After(15 * time.Second):
			t.Error("dev server did not stop")
		}
	}()
	base := "http://" + addr

	page := waitFor(t, base+"/", func(status int, body string) bool { return status == 200 })
	if !strings.Contains(page, "My Shop") || !strings.Contains(page, liveReloadScript) {
		t.Fatalf("welcome page:\n%s", page)
	}

	api := filepath.Join(dir, "routes", "api.go")
	orig, _ := os.ReadFile(api)
	os.WriteFile(api, bytes.Replace(orig, []byte(`"status": "ok"`), []byte(`"status": "changed"`), 1), 0o644)
	waitFor(t, base+"/api/health", func(_ int, body string) bool { return strings.Contains(body, "changed") })

	os.WriteFile(api, append(bytes.Clone(orig), []byte("\nfunc broken() { nope() }\n")...), 0o644)
	errPage := waitFor(t, base+"/", func(status int, _ string) bool { return status == 500 })
	if !strings.Contains(errPage, "undefined: nope") {
		t.Fatalf("build error page:\n%s", errPage)
	}

	os.WriteFile(api, orig, 0o644)
	waitFor(t, base+"/api/health", func(status int, body string) bool { return status == 200 && strings.Contains(body, `"ok"`) })
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func waitFor(t *testing.T, url string, ok func(status int, body string) bool) string {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			last = string(b)
			if ok(resp.StatusCode, last) {
				return last
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; last body:\n%s", url, last)
	return ""
}

func TestFrontendHelpers(t *testing.T) {
	for path, want := range map[string]bool{
		"resources/js/app.js": true, "resources/css/app.css": true, "public/build/x.js": true, "public/hot": true,
		"resources/views/home.html": false, "app/models/post.go": false,
	} {
		if viteOwned(path) != want {
			t.Errorf("viteOwned(%q) = %v", path, !want)
		}
	}
	var buf bytes.Buffer
	w := &prefixWriter{w: &buf, prefix: "vite"}
	w.Write([]byte("ready in 200ms\n\npartial"))
	w.Write([]byte(" line\n"))
	if buf.String() != "  vite ready in 200ms\n  vite partial line\n" {
		t.Errorf("prefixWriter = %q", buf.String())
	}

	dir := t.TempDir()
	p := &project{root: dir, module: "x"}
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n\ntool github.com/a-h/templ/cmd/templ\n"), 0o644)
	if argv, err := p.templCommand(); err != nil || strings.Join(argv, " ") != "go tool templ" {
		t.Errorf("templCommand = %v, %v", argv, err)
	}
	if p.hasTemplFiles() || p.viteConfig() != "" {
		t.Error("empty project has no templ files or vite config")
	}
	os.MkdirAll(filepath.Join(dir, "views"), 0o755)
	os.WriteFile(filepath.Join(dir, "views", "home.templ"), []byte("package views"), 0o644)
	os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(dir, "vite.config.js"), []byte(""), 0o644)
	if !p.hasTemplFiles() || p.viteConfig() != "vite.config.js" {
		t.Error("templ files or vite config not detected")
	}
	if classify([]string{"views/home.templ"}, true) != actionRestart {
		t.Error(".templ changes must rebuild")
	}
}

// TestStarterKits creates a project with each starter kit and runs the tests the
// kit ships with (auth flows and the notes demo). The htmx kit downloads templ.
func TestStarterKits(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles generated projects")
	}
	framework := frameworkSourceRoot()
	if framework == "" {
		t.Skip("framework source not available")
	}
	kits := []struct {
		stack string
		args  []string
		files []string
	}{
		{"web", []string{"--auth"}, []string{"routes/auth.go", "resources/views/auth/login.html", "tests/auth_test.go"}},
		{"htmx", nil, []string{"views/auth.templ", "views/auth_templ.go", "public/assets/htmx.min.js", "tests/notes_test.go"}},
		{"react", []string{"--no-npm"}, []string{"package.json", "resources/js/Pages/Dashboard.jsx", "app/providers/inertia_service_provider.go"}},
		{"vue", []string{"--no-npm"}, []string{"package.json", "resources/js/Pages/Dashboard.vue", "resources/views/app.html"}},
		{"api", nil, []string{"app/http/controllers/api/auth_controller.go", "routes/auth.go", "tests/api_test.go"}},
	}
	for _, kit := range kits {
		t.Run(kit.stack, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), "kit-"+kit.stack)
			args := append([]string{"new", dir, "--stack=" + kit.stack, "--framework=" + framework, "--no-git"}, kit.args...)
			if code, out := runCLI(t, context.Background(), args...); code != 0 {
				t.Fatalf("new failed (%d):\n%s", code, out)
			}
			for _, f := range kit.files {
				if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
					t.Errorf("missing %s", f)
				}
			}
			goCmd(t, dir, "vet", "./...")
			goCmd(t, dir, "test", "-count=1", "./...")
		})
	}
}
