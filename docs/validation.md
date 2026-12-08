# Validation

Describe the input with a struct, put the rules in tags, and call `c.Validate`:

```go
// app/http/requests/store_post_request.go
type StorePostRequest struct {
	Title   string   `form:"title"   json:"title"   validate:"required|max:255"`
	Body    string   `form:"body"    json:"body"    validate:"required"`
	Email   string   `form:"email"   json:"email"   validate:"required|email|unique:users,email"`
	Tags    []string `form:"tags"    json:"tags"    validate:"max:5" each:"alpha_dash|max:20"`
	Publish *bool    `form:"publish" json:"publish" validate:"required|boolean"`
}
```

```go
func (ctl *PostController) Store(c *http.Context) error {
	var req requests.StorePostRequest
	if err := c.Validate(&req); err != nil {
		return err
	}
	// req is bound and valid
}
```

`cogwheel make:request StorePostRequest` creates the struct.

When validation fails, returning the error is all you do:

- **JSON clients** (the `/api` group, or `Accept: application/json`) get a 422
  in Laravel's format:

  ```json
  {
    "message": "The title field is required. (and 1 more error)",
    "errors": {
      "title": ["The title field is required."],
      "email": ["The email has already been taken."]
    }
  }
  ```

- **Browsers** are redirected back to the form, with the errors and their input
  flashed to the session so the form can show them. This needs the session
  middleware (see [sessions](sessions.md)); without it they get a 422 page.

## How rules apply

- Rules use Laravel's names and syntax: `required|max:255|in:draft,live`.
- **Fields are optional unless marked `required`.** Other rules are skipped when
  the value is empty: nil, `""` or whitespace, or an empty slice or map.
- Numbers and booleans are never empty, so `min:1` applies to `0`, and `required`
  rejects their zero value. Use a pointer (`*int`, `*bool`) when zero is a valid
  answer; then `required` only rejects a missing value.
- A field reports errors under its input name: the `json` tag, else the `form`
  tag, else its snake_case name.
- All of a field's failing rules are reported, except that `required` stops at
  itself. Add `bail` to stop at a field's first failure.
- Nested structs and slices of structs are validated too, with keys such as
  `address.city` and `items.0.qty`. `each:"..."` applies rules to every element
  of a slice (`tags.0`, `tags.1`...).

## Rules

| Rule | Passes when the value... |
|---|---|
| `required` | is present and not empty (see above) |
| `required_if:field,value...` | is present when another field has one of the values |
| `required_unless:field,value...` | is present unless another field has one of the values |
| `required_with:a,b` / `required_without:a,b` | is present when any of the fields is present / missing |
| `accepted` / `declined` | is yes, on, 1, true / no, off, 0, false |
| `string`, `integer`, `numeric`, `boolean`, `array` | has that type (numeric and integer accept numeric strings) |
| `email`, `url`, `uuid`, `ulid`, `ip`, `ipv4`, `ipv6`, `json`, `timezone`, `hex_color` | is a valid one |
| `alpha`, `alpha_num`, `alpha_dash`, `ascii`, `lowercase`, `uppercase` | contains only those characters |
| `regex:/pattern/i`, `not_regex:pattern` | matches / doesn't match (put it last if the pattern contains `\|`) |
| `min:n`, `max:n`, `between:a,b`, `size:n` | has that size: characters for strings, value for numbers, items for slices and maps, kilobytes for files |
| `gt`, `gte`, `lt`, `lte` `:n` or `:field` | compares sizes with a number or another field |
| `digits:n`, `digits_between:a,b` | is a whole number with that many digits |
| `in:a,b`, `not_in:a,b` | is (every element is) one of the values / none of them |
| `starts_with:a,b`, `ends_with:a,b` | starts / ends with one of the values |
| `same:field`, `different:field` | equals / differs from another field |
| `confirmed` | equals `<field>_confirmation` (for passwords) |
| `date`, `date_format:2006-01-02` | is a date (a `time.Time`, or a string in a common format) / matches a Go layout |
| `before`, `after`, `before_or_equal`, `after_or_equal` `:date` | compares with a date, `today`, `tomorrow`, `yesterday`, `now` or another field |
| `distinct` | has no duplicate elements |
| `unique:table,column,ignoreID,ignoreColumn` | is not in the table (column defaults to the field name) |
| `exists:table,column` | is in the table |
| `file`, `image`, `mimes:jpg,pdf`, `mimetypes:image/*` | is an uploaded file (`*multipart.FileHeader`) of that kind |
| `nullable`, `sometimes`, `bail` | accepted for familiarity; fields are optional already |

`unique` and `exists` use the default database connection; the project's
`DatabaseServiceProvider` sets that up.

## Form-request hooks

The request struct can implement any of these on its pointer type:

```go
// Prepare normalizes input before it is validated.
func (r *UpdateUserRequest) Prepare(c *http.Context) error {
	r.Email = strings.ToLower(strings.TrimSpace(r.Email))
	return nil
}

// Authorize decides whether the user may make the request; false answers 403.
func (r *UpdateUserRequest) Authorize(c *http.Context) bool { return true }

// Rules adds rules that need runtime values. They replace the tag rules of the
// fields they name.
func (r *UpdateUserRequest) Rules(ctx context.Context) map[string]string {
	return map[string]string{"email": "required|email|unique:users,email," + strconv.Itoa(r.ID)}
}

// Messages customizes messages, keyed by "field.rule" or "rule".
func (r *UpdateUserRequest) Messages() map[string]string {
	return map[string]string{"email.unique": "That :attribute belongs to someone else."}
}

// Attributes names fields in messages.
func (r *UpdateUserRequest) Attributes() map[string]string {
	return map[string]string{"email": "email address"}
}

// After runs after the rules, for checks across fields.
func (r *UpdateUserRequest) After(ctx context.Context, errs *validation.Errors) {
	if r.EndsAt.Before(r.StartsAt) {
		errs.Add("ends_at", "The end must be after the start.")
	}
}
```

The `label:"..."` tag also names a field: `validate:"required" label:"e-mail address"`.

## Custom rules

```go
validation.Register("slug", func(f *validation.Field) (bool, error) {
	return slugPattern.MatchString(f.String()), nil
}, "The :attribute must be a URL slug.")
```

Then use it like any rule: `validate:"required|slug"`. Register rules at
startup, for example in `AppServiceProvider.Register`. `f.Params` holds the
rule's parameters (`:0`, `:1`... in the message), `f.Other(name)` reads another
field, and `f.Context()` the request context. `RegisterImplicit` registers a rule
that also runs on empty values. `validation.SetMessage` changes a built-in
message.

## Messages and translations

Messages read "The :attribute field is required.", with `first_name` shown as
"first name". Placeholders have capitalized forms (`:Attribute`). Size rules use
separate messages for strings, numbers, collections and files (`min.string`,
`min.numeric`, `min.array`, `min.file`).

A translator can supply messages per locale; the [translations](i18n.md) package
plugs in with `validation.UseTranslator`.

## Without HTTP

```go
err := validation.Struct(ctx, &input)
err = validation.Map(ctx, data, map[string]string{"title": "required|min:3", "tags.*": "max:20"})
err = validation.Value(ctx, "email", email, "required|email")

var errs *validation.Errors
if errors.As(err, &errs) {
	errs.First("title") // first message for a field
	errs.Has("email")
	errs.All()          // every message
	errs.Fields()       // map[string][]string
}
```

Errors other than `*validation.Errors` (an unknown rule name, a database that
can't be reached) are returned as they are and become 500s in handlers.
