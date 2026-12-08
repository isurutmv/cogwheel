// Package orm is Cogwheel's model layer: typed tables, columns and relations that
// `cogwheel generate` writes from the structs in app/models.
//
// You write a model:
//
//	type Post struct {
//		orm.Model
//		UserID    int64     `json:"user_id"`
//		Title     string    `json:"title"`
//		Published bool      `json:"published"`
//		Author    *User     `json:"author,omitempty"   orm:"belongsTo,foreignKey:user_id"`
//		Comments  []*Comment `json:"comments,omitempty" orm:"hasMany"`
//		orm.SoftDeletes
//	}
//
// The generator adds a typed table, models.Posts, whose fields are the columns and
// relations:
//
//	posts := models.Posts
//	page, err := posts.Query().
//		Where(posts.Published.IsTrue(), posts.CreatedAt.After(lastWeek)).
//		With(posts.Author, posts.Comments).
//		OrderBy(posts.CreatedAt.Desc()).
//		Paginate(ctx, 1, 15)
//
// Queries are checked by the compiler (posts.Title.Eq(42) doesn't build) and rows
// are scanned through generated code, without reflection.
//
// Tables find their connection through the Resolver set with Use; the
// application's DatabaseServiceProvider does this at boot. Queries made with a
// context from database.DB.Transaction run in that transaction.
package orm
