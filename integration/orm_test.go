package integration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/schema"
	"github.com/isurutmv/cogwheel/integration/models"
	"github.com/isurutmv/cogwheel/orm"
)

func createModelTables(t *testing.T, s *schema.Builder) {
	t.Helper()
	must(t, s.Create("users", func(t *schema.Blueprint) {
		t.ID()
		t.String("name")
		t.String("email").Unique()
		t.Boolean("active").Default(true)
		t.Integer("votes").Default(0)
		t.String("password").Default("")
		t.Timestamps()
	}))
	must(t, s.Create("profiles", func(t *schema.Blueprint) {
		t.ID()
		t.ForeignID("user_id").Constrained().CascadeOnDelete()
		t.Text("bio")
		t.Timestamps()
	}))
	must(t, s.Create("posts", func(t *schema.Blueprint) {
		t.ID()
		t.ForeignID("user_id").Constrained().CascadeOnDelete()
		t.String("title")
		t.String("slug")
		t.Text("body").Nullable()
		t.Boolean("published").Default(false)
		t.Timestamp("published_at").Nullable()
		t.JSON("meta").Nullable()
		t.Timestamps()
		t.SoftDeletes()
	}))
	must(t, s.Create("videos", func(t *schema.Blueprint) {
		t.ID()
		t.String("title")
		t.Timestamps()
	}))
	must(t, s.Create("comments", func(t *schema.Blueprint) {
		t.ID()
		t.Morphs("commentable")
		t.ForeignID("user_id").Nullable().Constrained().NullOnDelete()
		t.Text("body")
		t.Boolean("approved").Default(false)
		t.Timestamps()
	}))
	must(t, s.Create("tags", func(t *schema.Blueprint) {
		t.ID()
		t.String("name").Unique()
		t.Timestamps()
	}))
	must(t, s.Create("post_tag", func(t *schema.Blueprint) {
		t.ForeignID("post_id").Constrained().CascadeOnDelete()
		t.ForeignID("tag_id").Constrained().CascadeOnDelete()
		t.Primary("post_id", "tag_id")
	}))
	must(t, s.Create("images", func(t *schema.Blueprint) {
		t.ID()
		t.Morphs("imageable")
		t.String("url")
		t.Timestamps()
	}))
	must(t, s.Create("accounts", func(t *schema.Blueprint) {
		t.UUID("id").Primary()
		t.String("name")
		t.Timestamps()
	}))
	must(t, s.Create("app_settings", func(t *schema.Blueprint) {
		t.String("name").Primary()
		t.Text("value")
	}))
}

func ormSetup(t *testing.T, ctx context.Context, db *database.DB) {
	t.Helper()
	s := fresh(t, ctx, db)
	createModelTables(t, s)
	orm.UseDB(db)
}

func strp(s string) *string { return &s }

func TestORMCrud(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		ormSetup(t, ctx, db)
		users, posts := models.Users, models.Posts

		ann, err := users.Create(ctx, models.User{Name: "Ann", Email: "ann@example.com", Active: true})
		must(t, err)
		if ann.ID == 0 || ann.CreatedAt.IsZero() || ann.UpdatedAt.IsZero() {
			t.Fatalf("create didn't set id/timestamps: %+v", ann)
		}

		post, err := posts.Create(ctx, models.Post{
			UserID: ann.ID, Title: "Hello World", Body: strp("first"),
			Meta: orm.JSON[models.PostMeta]{Data: models.PostMeta{Tags: []string{"intro"}, Views: 3}},
		})
		must(t, err)
		if post.Slug != "hello-world" {
			t.Errorf("BeforeSave hook: slug = %q", post.Slug)
		}

		found, err := posts.Find(ctx, post.ID)
		must(t, err)
		if found.Title != "Hello World" || *found.Body != "first" || found.Meta.Data.Views != 3 || found.Meta.Data.Tags[0] != "intro" {
			t.Errorf("found = %+v meta=%+v", found, found.Meta.Data)
		}
		if !found.CreatedAt.Equal(post.CreatedAt) {
			t.Errorf("created_at round trip: %v != %v", found.CreatedAt, post.CreatedAt)
		}
		if _, err := posts.Find(ctx, 9999); !errors.Is(err, orm.ErrNotFound) {
			t.Errorf("missing find err = %v", err)
		}

		found.Title = "Hello Again"
		found.Body = nil
		must(t, posts.Save(ctx, found))
		again, _ := posts.Find(ctx, post.ID)
		if again.Title != "Hello Again" || again.Slug != "hello-again" || again.Body != nil {
			t.Errorf("after save = %+v", again)
		}
		// Saving only some columns leaves the others alone.
		again.Title = "Partial"
		again.Published = true
		must(t, posts.Save(ctx, again, posts.Published))
		partial, _ := posts.Find(ctx, post.ID)
		if partial.Title != "Hello Again" || !partial.Published {
			t.Errorf("partial save = %+v", partial)
		}

		// Soft delete, restore, force delete.
		must(t, posts.Delete(ctx, partial))
		if partial.DeletedAt == nil || !partial.Trashed() {
			t.Error("soft delete didn't set deleted_at")
		}
		if _, err := posts.Find(ctx, post.ID); !errors.Is(err, orm.ErrNotFound) {
			t.Errorf("soft-deleted post still found: %v", err)
		}
		trashed, err := posts.Query().OnlyTrashed().Count(ctx)
		if err != nil || trashed != 1 {
			t.Errorf("only trashed = %d, %v", trashed, err)
		}
		must(t, posts.Restore(ctx, partial))
		n, _ := posts.Count(ctx)
		if n != 1 || partial.DeletedAt != nil {
			t.Errorf("restore: count=%d deleted_at=%v", n, partial.DeletedAt)
		}
		must(t, posts.ForceDelete(ctx, partial))
		n, _ = posts.Query().WithTrashed().Count(ctx)
		if n != 0 {
			t.Errorf("force delete left %d rows", n)
		}

		// UUID keys and string keys.
		acct, err := models.Accounts.Create(ctx, models.Account{Name: "Acme"})
		must(t, err)
		if len(acct.ID) != 36 {
			t.Errorf("uuid = %q", acct.ID)
		}
		got, err := models.Accounts.Find(ctx, acct.ID)
		if err != nil || got.Name != "Acme" {
			t.Errorf("find uuid = %+v, %v", got, err)
		}
		setting, err := models.Settings.Create(ctx, models.Setting{Name: "theme", Value: "dark"})
		must(t, err)
		setting.Value = "light"
		must(t, models.Settings.Save(ctx, setting))
		s2, _ := models.Settings.Find(ctx, "theme")
		if s2.Value != "light" {
			t.Errorf("setting = %+v", s2)
		}

		// FirstOrCreate / UpdateOrCreate.
		tag1, err := models.Tags.FirstOrCreate(ctx, models.Tag{Name: "go"}, models.Tags.Name)
		must(t, err)
		tag2, err := models.Tags.FirstOrCreate(ctx, models.Tag{Name: "go"}, models.Tags.Name)
		must(t, err)
		if tag1.ID != tag2.ID {
			t.Errorf("FirstOrCreate created twice: %d %d", tag1.ID, tag2.ID)
		}
		u2, err := users.UpdateOrCreate(ctx, models.User{Name: "Ann B", Email: "ann@example.com", Votes: 7}, users.Email)
		must(t, err)
		if u2.ID != ann.ID || u2.Name != "Ann B" || !u2.CreatedAt.Equal(ann.CreatedAt) {
			t.Errorf("UpdateOrCreate = %+v (ann id %d)", u2, ann.ID)
		}
		must(t, users.Refresh(ctx, ann))
		if ann.Votes != 7 {
			t.Errorf("refresh votes = %d", ann.Votes)
		}
	})
}

func seedBlog(t *testing.T, ctx context.Context) (ann, bob *models.User, posts []*models.Post) {
	t.Helper()
	var err error
	ann, err = models.Users.Create(ctx, models.User{Name: "Ann", Email: "ann@example.com", Active: true, Votes: 10})
	must(t, err)
	bob, err = models.Users.Create(ctx, models.User{Name: "Bob", Email: "bob@example.com", Votes: 3})
	must(t, err)
	_, err = models.Users.Create(ctx, models.User{Name: "Cid", Email: "cid@example.com"})
	must(t, err)
	_, err = models.Users.Profile.Create(ctx, ann, models.Profile{Bio: "Writer"})
	must(t, err)
	goTag, _ := models.Tags.Create(ctx, models.Tag{Name: "go"})
	dbTag, _ := models.Tags.Create(ctx, models.Tag{Name: "db"})
	for i, title := range []string{"Go 100% Fast", "Databases", "Draft", "Old News"} {
		owner := ann
		if i == 3 {
			owner = bob
		}
		p, err := models.Posts.Create(ctx, models.Post{UserID: owner.ID, Title: title, Published: i != 2})
		must(t, err)
		posts = append(posts, p)
	}
	must(t, models.Posts.Tags.Attach(ctx, posts[0], goTag.ID, dbTag.ID))
	must(t, models.Posts.Tags.Attach(ctx, posts[1], dbTag.ID))
	_, err = models.Posts.Comments.Create(ctx, posts[0], models.Comment{Body: "Nice", Approved: true, UserID: &bob.ID})
	must(t, err)
	_, err = models.Posts.Comments.Create(ctx, posts[0], models.Comment{Body: "Spam"})
	must(t, err)
	vid, _ := models.Videos.Create(ctx, models.Video{Title: "Talk"})
	_, err = models.Videos.Comments.Create(ctx, vid, models.Comment{Body: "Great talk", Approved: true})
	must(t, err)
	_, err = models.Posts.Cover.Create(ctx, posts[0], models.Image{URL: "/cover.png"})
	must(t, err)
	return ann, bob, posts
}

func TestORMQueries(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		ormSetup(t, ctx, db)
		ann, bob, seeded := seedBlog(t, ctx)
		posts, users := models.Posts, models.Users

		published, err := posts.Query().Scope(models.Published).OrderBy(posts.ID.Asc()).Get(ctx)
		must(t, err)
		if len(published) != 3 || published[0].Title != "Go 100% Fast" {
			t.Errorf("published = %d", len(published))
		}
		// Contains escapes LIKE wildcards: "100%" matches literally.
		pct, _ := posts.Where(posts.Title.Contains("100%")).Count(ctx)
		none, _ := posts.Where(posts.Title.Contains("10%0")).Count(ctx)
		if pct != 1 || none != 0 {
			t.Errorf("contains: %d / %d", pct, none)
		}
		either, _ := posts.Query().Where(posts.UserID.Eq(ann.ID)).
			Where(database.Or(posts.Title.StartsWith("go"), posts.Title.EndsWith("BASES"))).Count(ctx)
		if either != 2 {
			t.Errorf("or group = %d", either)
		}
		in, _ := users.Where(users.Name.In("Ann", "Bob"), users.Votes.Gte(3)).Count(ctx)
		if in != 2 {
			t.Errorf("in+gte = %d", in)
		}
		nulls, _ := posts.Where(posts.Body.IsNull(), posts.PublishedAt.IsNull()).Count(ctx)
		if nulls != 4 {
			t.Errorf("is null = %d", nulls)
		}
		recent, _ := posts.Where(posts.CreatedAt.After(time.Now().Add(-time.Hour))).Count(ctx)
		if recent != 4 {
			t.Errorf("after = %d", recent)
		}

		titles, err := orm.Pluck(ctx, posts.Query().OrderBy(posts.Title.Asc()), posts.Title)
		must(t, err)
		if len(titles) != 4 || titles[0] != "Databases" {
			t.Errorf("pluck = %v", titles)
		}

		// Relation existence.
		authors, _ := users.Where(users.Posts.Has()).Count(ctx)
		lonely, _ := users.Where(users.Posts.DoesntHave()).Count(ctx)
		if authors != 2 || lonely != 1 {
			t.Errorf("has posts = %d, without = %d", authors, lonely)
		}
		approved, _ := posts.Where(posts.Comments.Has(models.Comments.Approved.IsTrue())).Count(ctx)
		tagged, _ := posts.Where(posts.Tags.Has(models.Tags.Name.Eq("go"))).Count(ctx)
		withAuthor, _ := posts.Where(posts.Author.Has(users.Active.IsTrue())).Count(ctx)
		if approved != 1 || tagged != 1 || withAuthor != 3 {
			t.Errorf("approved=%d tagged=%d activeAuthor=%d", approved, tagged, withAuthor)
		}

		// Bulk update and delete.
		changed, err := posts.Where(posts.UserID.Eq(bob.ID)).Update(ctx, posts.Published.Set(false))
		if err != nil || changed != 1 {
			t.Errorf("bulk update = %d, %v", changed, err)
		}
		gone, _ := posts.Where(posts.Published.IsFalse()).Delete(ctx)
		if gone != 2 {
			t.Errorf("bulk soft delete = %d", gone)
		}
		left, _ := posts.Count(ctx)
		all, _ := posts.Query().WithTrashed().Count(ctx)
		if left != 2 || all != 4 {
			t.Errorf("after bulk delete: %d visible, %d total", left, all)
		}
		back, _ := posts.Where(posts.Title.Eq("Draft")).Restore(ctx)
		if back != 1 {
			t.Errorf("bulk restore = %d", back)
		}

		// Pagination.
		page, err := posts.Query().OrderBy(posts.ID.Asc()).Paginate(ctx, 1, 2)
		must(t, err)
		if page.Total != 3 || len(page.Items) != 2 || page.LastPage != 2 {
			t.Errorf("page = total %d items %d last %d", page.Total, len(page.Items), page.LastPage)
		}
		js, _ := json.Marshal(page)
		if !strings.Contains(string(js), `"meta":{"current_page":1,"per_page":2,"total":3`) {
			t.Errorf("page json = %s", js)
		}

		var walked []string
		cursor := ""
		for i := 0; i < 5; i++ {
			cp, err := posts.Query().OrderBy(posts.Title.Desc()).CursorPaginate(ctx, 2, cursor)
			must(t, err)
			for _, p := range cp.Items {
				walked = append(walked, p.Title)
			}
			if cp.NextCursor == "" {
				break
			}
			cursor = cp.NextCursor
		}
		if strings.Join(walked, ",") != "Go 100% Fast,Draft,Databases" {
			t.Errorf("cursor walk = %v", walked)
		}
		first, _ := posts.Query().OrderBy(posts.Title.Desc()).CursorPaginate(ctx, 2, "")
		second, _ := posts.Query().OrderBy(posts.Title.Desc()).CursorPaginate(ctx, 2, first.NextCursor)
		prev, err := posts.Query().OrderBy(posts.Title.Desc()).CursorPaginate(ctx, 2, second.PrevCursor)
		must(t, err)
		if len(prev.Items) != 2 || prev.Items[0].Title != "Go 100% Fast" || prev.PrevCursor != "" {
			t.Errorf("prev page = %v prev=%q", titlesOf(prev.Items), prev.PrevCursor)
		}
		if _, err := posts.Query().CursorPaginate(ctx, 2, "garbage!"); err == nil {
			t.Error("bad cursor accepted")
		}

		var chunked int
		must(t, posts.Query().Chunk(ctx, 2, func(ps []*models.Post) error { chunked += len(ps); return nil }))
		var streamed int
		for p, err := range posts.Query().Each(ctx) {
			must(t, err)
			if p.ID != 0 {
				streamed++
			}
		}
		if chunked != 3 || streamed != 3 {
			t.Errorf("chunk=%d each=%d", chunked, streamed)
		}
		_ = seeded
	})
}

func titlesOf(ps []*models.Post) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Title
	}
	return out
}

func TestORMRelations(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		ormSetup(t, ctx, db)
		ann, bob, seeded := seedBlog(t, ctx)
		posts, users, comments := models.Posts, models.Users, models.Comments

		list, err := posts.Query().
			With(posts.Author, posts.Tags, posts.Cover, posts.Comments.With(comments.User).Scope(func(q *orm.Query[models.Comment]) {
				q.OrderBy(comments.ID.Asc())
			})).
			OrderBy(posts.ID.Asc()).
			Get(ctx)
		must(t, err)
		p0 := list[0]
		if p0.Author == nil || p0.Author.Name != "Ann" {
			t.Errorf("author = %+v", p0.Author)
		}
		if len(p0.Tags) != 2 || len(list[1].Tags) != 1 || len(list[2].Tags) != 0 || list[2].Tags == nil {
			t.Errorf("tags = %d %d %v", len(p0.Tags), len(list[1].Tags), list[2].Tags)
		}
		if len(p0.Comments) != 2 || p0.Comments[0].User == nil || p0.Comments[0].User.Name != "Bob" || p0.Comments[1].User != nil {
			t.Errorf("comments = %+v", p0.Comments)
		}
		if p0.Cover == nil || p0.Cover.URL != "/cover.png" || list[1].Cover != nil {
			t.Errorf("cover = %+v", p0.Cover)
		}
		if list[3].Author == nil || list[3].Author.ID != bob.ID {
			t.Errorf("bob's post author = %+v", list[3].Author)
		}

		// Constrained eager load.
		only, _ := posts.Query().With(posts.Comments.Where(comments.Approved.IsTrue())).Find(ctx, seeded[0].ID)
		if len(only.Comments) != 1 || only.Comments[0].Body != "Nice" {
			t.Errorf("approved comments = %+v", only.Comments)
		}

		// hasOne / hasMany from the user side, with nested relations.
		u, err := users.Query().With(users.Profile, users.Posts.With(posts.Tags)).Find(ctx, ann.ID)
		must(t, err)
		if u.Profile == nil || u.Profile.Bio != "Writer" || len(u.Posts) != 3 || len(u.Posts[0].Tags) != 2 {
			t.Errorf("user relations: profile=%+v posts=%d", u.Profile, len(u.Posts))
		}
		b, _ := users.Query().With(users.Profile).Find(ctx, bob.ID)
		if b.Profile != nil {
			t.Error("bob shouldn't have a profile")
		}

		// morphTo resolves to different model types.
		cs, err := comments.Query().With(comments.Commentable).OrderBy(comments.ID.Asc()).Get(ctx)
		must(t, err)
		if p, ok := cs[0].Commentable.(*models.Post); !ok || p.Title != "Go 100% Fast" {
			t.Errorf("comment 0 commentable = %#v", cs[0].Commentable)
		}
		if v, ok := cs[2].Commentable.(*models.Video); !ok || v.Title != "Talk" {
			t.Errorf("comment 2 commentable = %#v", cs[2].Commentable)
		}

		// Of / Get / Load.
		recent, err := posts.Comments.Of(seeded[0]).Where(comments.Approved.IsFalse()).Get(ctx)
		if err != nil || len(recent) != 1 {
			t.Errorf("of = %d, %v", len(recent), err)
		}
		author, err := posts.Author.Get(ctx, seeded[3])
		if err != nil || author.ID != bob.ID {
			t.Errorf("belongsTo get = %+v, %v", author, err)
		}
		loose, _ := posts.Query().OrderBy(posts.ID.Asc()).Get(ctx)
		must(t, posts.Load(ctx, loose, posts.Author))
		if loose[0].Author == nil {
			t.Error("Load didn't set author")
		}

		// Associate copies the key.
		p := &models.Post{Title: "Moved"}
		posts.Author.Associate(p, bob)
		if p.UserID != bob.ID || p.Author != bob {
			t.Errorf("associate = %+v", p)
		}

		// Pivot management.
		tags, _ := models.Tags.Query().OrderBy(models.Tags.ID.Asc()).Get(ctx)
		must(t, posts.Tags.Sync(ctx, seeded[2], tags[1].ID))
		must(t, posts.Tags.Sync(ctx, seeded[0], []int64{tags[1].ID}))
		got, _ := posts.Tags.Get(ctx, seeded[0])
		if len(got) != 1 || got[0].Name != "db" {
			t.Errorf("after sync = %v", got)
		}
		n, err := posts.Tags.Detach(ctx, seeded[0])
		if err != nil || n != 1 {
			t.Errorf("detach all = %d, %v", n, err)
		}
		withPosts, _ := models.Tags.Query().With(models.Tags.Posts).Find(ctx, tags[1].ID)
		if len(withPosts.Posts) != 2 {
			t.Errorf("tag posts = %d", len(withPosts.Posts))
		}

		// ORM calls join the transaction carried by the context.
		boom := errors.New("boom")
		err = db.Transaction(ctx, func(ctx context.Context) error {
			if _, err := users.Create(ctx, models.User{Name: "Tx", Email: "tx@example.com"}); err != nil {
				return err
			}
			return boom
		})
		if !errors.Is(err, boom) {
			t.Errorf("tx err = %v", err)
		}
		if exists, _ := users.Where(users.Email.Eq("tx@example.com")).Exists(ctx); exists {
			t.Error("rolled-back user exists")
		}
	})
}
