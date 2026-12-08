package models

import "github.com/isurutmv/cogwheel/orm"

// Comment is a reader's comment on a post, stored in the "comments" table.
type Comment struct {
	orm.Model
	PostID     int64  `json:"post_id"`
	AuthorName string `json:"author_name"`
	Body       string `json:"body"`
	Post       *Post  `json:"post,omitempty" orm:"belongsTo"`
}
