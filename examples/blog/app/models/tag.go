package models

import "github.com/isurutmv/cogwheel/orm"

// Tag labels posts, stored in the "tags" table and linked through "post_tag".
type Tag struct {
	orm.Model
	Name  string  `json:"name"`
	Posts []*Post `json:"posts,omitempty" orm:"manyToMany"`
}
