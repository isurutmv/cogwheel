// Package models exercises every ORM feature. The *_gen.go files are written by
// `go test -run TestGenerated -update` (the same generator as `cogwheel generate`).
package models

import (
	"context"
	"strings"
	"time"

	"github.com/isurutmv/cogwheel/orm"
)

type User struct {
	orm.Model
	Name     string   `json:"name"`
	Email    string   `json:"email"`
	Active   bool     `json:"active"`
	Votes    int      `json:"votes"`
	Password string   `json:"-"`
	Profile  *Profile `json:"profile,omitempty" orm:"hasOne"`
	Posts    []*Post  `json:"posts,omitempty" orm:"hasMany"`
}

type Profile struct {
	orm.Model
	UserID int64  `json:"user_id"`
	Bio    string `json:"bio"`
	User   *User  `json:"user,omitempty" orm:"belongsTo"`
}

type PostMeta struct {
	Tags  []string `json:"tags"`
	Views int      `json:"views"`
}

type Post struct {
	orm.Model
	UserID      int64              `json:"user_id"`
	Title       string             `json:"title"`
	Slug        string             `json:"slug"`
	Body        *string            `json:"body"`
	Published   bool               `json:"published"`
	PublishedAt *time.Time         `json:"published_at"`
	Meta        orm.JSON[PostMeta] `json:"meta"`
	Author      *User              `json:"author,omitempty" orm:"belongsTo,foreignKey:user_id"`
	Comments    []*Comment         `json:"comments,omitempty" orm:"morphMany:commentable"`
	Tags        []*Tag             `json:"tags,omitempty" orm:"manyToMany"`
	Cover       *Image             `json:"cover,omitempty" orm:"morphOne:imageable"`
	orm.SoftDeletes

	saves int // not a column
}

// BeforeSave keeps the slug in sync with the title.
func (p *Post) BeforeSave(ctx context.Context) error {
	p.Slug = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(p.Title), " ", "-"))
	p.saves++
	return nil
}

// Saves reports how many times BeforeSave ran on this value.
func (p *Post) Saves() int { return p.saves }

// Published is a scope.
func Published(q *orm.Query[Post]) { q.Where(Posts.Published.IsTrue()) }

type Video struct {
	orm.Model
	Title    string     `json:"title"`
	Comments []*Comment `json:"comments,omitempty" orm:"morphMany:commentable"`
}

type Comment struct {
	orm.Model
	CommentableID   int64  `json:"commentable_id"`
	CommentableType string `json:"commentable_type"`
	UserID          *int64 `json:"user_id"`
	Body            string `json:"body"`
	Approved        bool   `json:"approved"`
	Commentable     any    `json:"commentable,omitempty" orm:"morphTo"`
	User            *User  `json:"user,omitempty" orm:"belongsTo"`
}

type Tag struct {
	orm.Model
	Name  string  `json:"name"`
	Posts []*Post `json:"posts,omitempty" orm:"manyToMany"`
}

type Image struct {
	orm.Model
	ImageableID   int64  `json:"imageable_id"`
	ImageableType string `json:"imageable_type"`
	URL           string `json:"url" db:"url"`
}

// Account has a UUID key generated on create.
type Account struct {
	orm.UUIDModel
	Name string `json:"name"`
}

// Setting has a hand-picked table and string key.
//
//cogwheel:model table=app_settings key=name
type Setting struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Member is an authenticatable user, for the auth tests.
type Member struct {
	orm.Model
	Name            string     `json:"name"`
	Email           string     `json:"email"`
	Password        string     `json:"-"`
	RememberToken   *string    `json:"-"`
	EmailVerifiedAt *time.Time `json:"email_verified_at"`
}

func (m *Member) AuthID() any              { return m.ID }
func (m *Member) AuthPassword() string     { return m.Password }
func (m *Member) SetAuthPassword(h string) { m.Password = h }
func (m *Member) AuthEmail() string        { return m.Email }
func (m *Member) AuthEmailVerified() bool  { return m.EmailVerifiedAt != nil }
func (m *Member) MarkAuthEmailVerified()   { now := time.Now(); m.EmailVerifiedAt = &now }
func (m *Member) AuthRememberToken() string {
	if m.RememberToken == nil {
		return ""
	}
	return *m.RememberToken
}
func (m *Member) SetAuthRememberToken(t string) { m.RememberToken = &t }
