# Authorization

[Authentication](auth.md) says who the user is; the `authz` package decides what
they may do. Write the rules as **gates** (named abilities) or **policies**
(abilities on one kind of model), then check them in handlers and templates.

## Gates

```go
authz.Define("view-reports", func(ctx context.Context, user *models.User) bool {
	return user.IsAdmin
})

authz.Define("edit-comment", func(ctx context.Context, user *models.User, c *models.Comment) bool {
	return c.UserID == user.ID
})
```

A gate is a function taking a context, the user (with your user model's type)
and any arguments the check passes. It returns `bool`, or `error` to deny with a
message:

```go
authz.Define("refund", func(ctx context.Context, user *models.User, order *models.Order) error {
	if time.Since(order.CreatedAt) > 30*24*time.Hour {
		return authz.Forbidden("Orders can only be refunded within 30 days.")
	}
	return nil
})
```

Define gates at startup, in `AuthServiceProvider`. Defining one with the wrong
shape panics there, so mistakes show up when the app starts.

## Policies

A policy groups the abilities on a model. `cogwheel make:policy PostPolicy` creates
`app/policies/post_policy.go` and registers it in `AuthServiceProvider`:

```go
type PostPolicy struct{}

func (PostPolicy) ViewAny(ctx context.Context, user *models.User) bool { return true }
func (PostPolicy) Create(ctx context.Context, user *models.User) bool  { return user.EmailVerifiedAt != nil }

func (PostPolicy) Update(ctx context.Context, user *models.User, post *models.Post) bool {
	return post.UserID == user.ID
}

func (PostPolicy) Delete(ctx context.Context, user *models.User, post *models.Post) error {
	if post.UserID != user.ID {
		return authz.NotFound() // don't reveal that the post exists
	}
	return nil
}
```

```go
authz.Policy[*models.Post](policies.PostPolicy{})
```

Checking an ability with a `*models.Post` as the first argument calls the
policy's method for it. Methods are named after abilities: `update` calls
`Update`, and `view-any`, `view_any` or `viewAny` call `ViewAny`. When the policy
has no such method, a gate with the ability's name is used, and otherwise the
check is denied.

For abilities that need no model instance, such as `create`, pass a typed nil to
pick the policy:

```go
authz.Allows(c, "create", (*models.Post)(nil))
```

## Checking abilities

```go
func (ctl *PostController) Update(c *http.Context) error {
	post, err := models.Posts.Find(c, c.Param("post"))
	if err != nil {
		return err
	}
	if err := authz.Authorize(c, "update", post); err != nil {
		return err // 403 "This action is unauthorized.", or the policy's own error
	}
	// ...
}
```

| Function | |
|---|---|
| `authz.Authorize(c, ability, args...)` | nil, or an error to return: 403 (or what the gate or policy returned), 401 for guests |
| `authz.Allows(c, ability, args...)` / `authz.Denies` | a bool |
| `authz.Any(c, []string{"update", "delete"}, post)` | whether any of the abilities is allowed |
| `authz.ForUser(user).Allows(ctx, ability, args...)` | checks another user, e.g. in a job |

Guests are always denied. A `nil` model argument is denied too, since there is
nothing to check it against. Passing arguments of the wrong type is a bug, and
`Authorize` returns an error that says so (a 500) instead of a denial.

As middleware, for abilities that need no model:

```go
r.Middleware(auth.Authenticate(), authz.Can("view-reports")).Get("/reports", reports.Index)
```

Form requests can authorize too:

```go
func (r *StorePostRequest) Authorize(c *http.Context) bool {
	return authz.Allows(c, "create", (*models.Post)(nil))
}
```

## In templates

```html
{{if .auth.Can "update" .post}}
	<a href="{{route "posts.edit" .post.ID}}">Edit</a>
{{end}}
```

## Before hooks

A Before hook sees every check first. Return `authz.Allow` or `authz.Deny` to
decide, or `authz.Next` to carry on:

```go
authz.Before(func(ctx context.Context, u auth.Authenticatable, ability string, args ...any) authz.Result {
	if u.(*models.User).IsAdmin {
		return authz.Allow
	}
	return authz.Next
})
```

A policy can have its own `Before`, for checks on its model only:

```go
func (PostPolicy) Before(ctx context.Context, u auth.Authenticatable, ability string) authz.Result {
	if u.(*models.User).IsModerator && ability != "delete" {
		return authz.Allow
	}
	return authz.Next
}
```

## API token abilities

Gates and policies decide what a *user* may do. An API token can be limited
further with [abilities](auth.md#api-tokens); check both when it matters:

```go
if !auth.TokenCan(c, "posts:write") {
	return authz.Forbidden("This token can't edit posts.")
}
if err := authz.Authorize(c, "update", post); err != nil {
	return err
}
```

## Separate gates

The package functions use a default gate. `authz.New()` makes another, for tests
or for modules that keep their own rules, and `authz.Use(g)` replaces the
default.
