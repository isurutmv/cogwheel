package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProviderDiscoveryAndRegistration(t *testing.T) {
	pkg := t.TempDir()
	os.WriteFile(filepath.Join(pkg, "go.mod"), []byte("module example.com/acme/cogwheel-billing\n\ngo 1.25\n"), 0o644)
	os.WriteFile(filepath.Join(pkg, "billing.go"), []byte(`package billing

import "github.com/isurutmv/cogwheel/foundation"

type BillingServiceProvider struct{}

func (p *BillingServiceProvider) Register(app *foundation.Application) error { return nil }

// NotAServiceProvider has no Register method.
type NotAServiceProvider struct{}

type helper struct{}
`), 0o644)
	got, err := findProviders(pkg)
	if err != nil || len(got) != 1 || got[0] != "BillingServiceProvider" {
		t.Fatalf("providers = %v, %v", got, err)
	}
	line, imp, alias, err := providerRegistration("example.com/acme/cogwheel-billing", pkg, got[0])
	if err != nil || line != "&billing.BillingServiceProvider{}," || imp != "example.com/acme/cogwheel-billing" || alias != "billing" {
		t.Fatalf("registration = %q %q %q %v", line, imp, alias, err)
	}

	file := filepath.Join(t.TempDir(), "providers.go")
	os.WriteFile(file, []byte(`package bootstrap

import (
	"github.com/isurutmv/cogwheel/foundation"

	"shop/app/providers"
)

func Providers() []foundation.Provider {
	return []foundation.Provider{
		&providers.AppServiceProvider{},
		// cogwheel:providers
	}
}
`), 0o644)
	for range 2 { // twice: the second changes nothing
		if ok, err := registerProvider(file, line, imp, alias); !ok || err != nil {
			t.Fatalf("register = %v, %v", ok, err)
		}
	}
	src, _ := os.ReadFile(file)
	s := string(src)
	if strings.Count(s, "&billing.BillingServiceProvider{},") != 1 ||
		!strings.Contains(s, "\tbilling \"example.com/acme/cogwheel-billing\"\n)") ||
		strings.Index(s, "&providers.AppServiceProvider{}") > strings.Index(s, "&billing.") {
		t.Errorf("providers.go:\n%s", s)
	}

	env := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(env, []byte("APP_NAME=Shop\nSTRIPE_KEY=existing"), 0o644)
	added := appendEnv(env, map[string]string{"STRIPE_KEY": "", "STRIPE_SECRET": "x"}, "example.com/stripe")
	b, _ := os.ReadFile(env)
	if len(added) != 1 || added[0] != "STRIPE_SECRET" || !strings.HasSuffix(string(b), "\n\n# example.com/stripe\nSTRIPE_SECRET=x\n") {
		t.Errorf("env = %v\n%s", added, b)
	}
}
