package cache

import (
	"github.com/isurutmv/cogwheel/console"
)

// Commands returns cache:clear and cache:forget for a project's console.
func Commands(m *Manager) []console.Command {
	return []console.Command{&clearCmd{m}, &forgetCmd{m}}
}

type clearCmd struct{ m *Manager }

func (*clearCmd) Signature() string {
	return `cache:clear
		{store? : The store to clear (default: the default store)}
		{--tags=* : Clear only values with these tags}`
}
func (*clearCmd) Description() string { return "Remove everything from a cache store" }
func (c *clearCmd) Handle(ctx *console.Context) error {
	r, err := c.m.Store(ctx.Argument("store"))
	if err != nil {
		return err
	}
	if tags := ctx.Options("tags"); len(tags) > 0 {
		r = r.Tags(tags...)
	}
	if err := r.Flush(ctx.Context()); err != nil {
		return err
	}
	ctx.Success("Cache cleared.")
	return nil
}

type forgetCmd struct{ m *Manager }

func (*forgetCmd) Signature() string {
	return `cache:forget
		{key : The key to remove}
		{store? : The store (default: the default store)}`
}
func (*forgetCmd) Description() string { return "Remove a key from a cache store" }
func (c *forgetCmd) Handle(ctx *console.Context) error {
	r, err := c.m.Store(ctx.Argument("store"))
	if err != nil {
		return err
	}
	if err := r.Forget(ctx.Context(), ctx.Argument("key")); err != nil {
		return err
	}
	ctx.Success("Removed %s from the cache.", ctx.Argument("key"))
	return nil
}
