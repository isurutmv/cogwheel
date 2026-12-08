package models

import "github.com/isurutmv/cogwheel/orm"

// Post is a blog post, stored in the "posts" table.
type Post struct {
	orm.Model
	UserID    int64      `json:"user_id"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	Published bool       `json:"published"`
	Author    *User      `json:"author,omitempty" orm:"belongsTo,foreignKey:user_id"`
	Comments  []*Comment `json:"comments,omitempty" orm:"hasMany"`
	Tags      []*Tag     `json:"tags,omitempty" orm:"manyToMany"`
	orm.SoftDeletes
}

// PublishedPosts is a scope that keeps published posts:
//
//	models.Posts.Query().Scope(models.PublishedPosts)
func PublishedPosts(q *orm.Query[Post]) { q.Where(Posts.Published.IsTrue()) }
