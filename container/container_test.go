package container_test

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/isurutmv/cogwheel/container"
)

type Greeter interface{ Greet() string }

type english struct{ name string }

func (e *english) Greet() string { return "hello " + e.name }

type Config struct{ Name string }

func TestSingletonResolvesOnce(t *testing.T) {
	c := container.New()
	var calls atomic.Int32
	container.Singleton(c, func(*container.Container) (*Config, error) {
		calls.Add(1)
		return &Config{Name: "cogwheel"}, nil
	})

	a := container.MustMake[*Config](c)
	b := container.MustMake[*Config](c)
	if a != b {
		t.Fatal("singleton returned different instances")
	}
	if calls.Load() != 1 {
		t.Fatalf("factory ran %d times, want 1", calls.Load())
	}
}

func TestBindIsTransient(t *testing.T) {
	c := container.New()
	container.Bind(c, func(*container.Container) (*Config, error) { return &Config{}, nil })
	if container.MustMake[*Config](c) == container.MustMake[*Config](c) { //nolint:staticcheck // two calls must differ
		t.Fatal("transient binding returned the same instance twice")
	}
}

func TestInterfaceBindingAndDependencies(t *testing.T) {
	c := container.New()
	container.Instance(c, &Config{Name: "ada"})
	container.Singleton(c, func(c *container.Container) (Greeter, error) {
		cfg, err := container.Make[*Config](c)
		if err != nil {
			return nil, err
		}
		return &english{name: cfg.Name}, nil
	})

	g, err := container.Make[Greeter](c)
	if err != nil {
		t.Fatal(err)
	}
	if got := g.Greet(); got != "hello ada" {
		t.Fatalf("Greet() = %q", got)
	}
}

func TestNamedBindings(t *testing.T) {
	c := container.New()
	container.InstanceNamed(c, "primary", &Config{Name: "primary"})
	container.InstanceNamed(c, "replica", &Config{Name: "replica"})

	if got := container.MustMakeNamed[*Config](c, "replica").Name; got != "replica" {
		t.Fatalf("got %q", got)
	}
	if container.Has[*Config](c) {
		t.Fatal("unnamed binding should not exist")
	}
	if !container.HasNamed[*Config](c, "primary") {
		t.Fatal("named binding should exist")
	}
}

func TestNotBound(t *testing.T) {
	c := container.New()
	_, err := container.Make[*Config](c)
	if !errors.Is(err, container.ErrNotBound) {
		t.Fatalf("err = %v, want ErrNotBound", err)
	}
}

func TestCircularDependencyIsReported(t *testing.T) {
	type A struct{}
	type B struct{}
	c := container.New()
	container.Singleton(c, func(c *container.Container) (*A, error) {
		_, err := container.Make[*B](c)
		return &A{}, err
	})
	container.Singleton(c, func(c *container.Container) (*B, error) {
		_, err := container.Make[*A](c)
		return &B{}, err
	})

	_, err := container.Make[*A](c)
	if !errors.Is(err, container.ErrCircular) {
		t.Fatalf("err = %v, want ErrCircular", err)
	}
	var re *container.ResolveError
	if !errors.As(err, &re) || len(re.Path) != 3 {
		t.Fatalf("expected path A -> B -> A, got %v", err)
	}
	if !strings.Contains(err.Error(), "->") {
		t.Fatalf("error should show the resolution path: %v", err)
	}
}

func TestFailedSingletonIsRetried(t *testing.T) {
	c := container.New()
	attempts := 0
	container.Singleton(c, func(*container.Container) (*Config, error) {
		attempts++
		if attempts == 1 {
			return nil, errors.New("not ready")
		}
		return &Config{}, nil
	})
	if _, err := container.Make[*Config](c); err == nil {
		t.Fatal("first resolution should fail")
	}
	if _, err := container.Make[*Config](c); err != nil {
		t.Fatalf("second resolution should succeed: %v", err)
	}
}

func TestNilInterfaceResult(t *testing.T) {
	c := container.New()
	container.Bind(c, func(*container.Container) (Greeter, error) { return nil, nil })
	g, err := container.Make[Greeter](c)
	if err != nil || g != nil {
		t.Fatalf("got %v, %v", g, err)
	}
}

func TestConcurrentSingleton(t *testing.T) {
	c := container.New()
	var calls atomic.Int32
	container.Singleton(c, func(*container.Container) (*Config, error) {
		calls.Add(1)
		return &Config{}, nil
	})
	var wg sync.WaitGroup
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			container.MustMake[*Config](c)
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("factory ran %d times", calls.Load())
	}
}
