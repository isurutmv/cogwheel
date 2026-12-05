package naming

import "testing"

func TestConversions(t *testing.T) {
	cases := []struct {
		fn       func(string) string
		in, want string
	}{
		{Snake, "BlogPost", "blog_post"},
		{Snake, "UserID", "user_id"},
		{Snake, "HTMLBody", "html_body"},
		{Snake, "ID", "id"},
		{Snake, "EmailVerifiedAt", "email_verified_at"},
		{Studly, "blog_post", "BlogPost"},
		{Studly, "create-posts table", "CreatePostsTable"},
		{Camel, "blog_post", "blogPost"},
		{Kebab, "BlogPost", "blog-post"},
		{Title, "my-blog", "My Blog"},
		{Plural, "post", "posts"},
		{Plural, "category", "categories"},
		{Plural, "box", "boxes"},
		{Plural, "status", "statuses"},
		{Plural, "day", "days"},
		{Plural, "blog_post", "blog_posts"},
		{Plural, "BlogPost", "BlogPosts"},
		{Plural, "Person", "People"},
		{Plural, "news", "news"},
		{Singular, "posts", "post"},
		{Singular, "categories", "category"},
		{Singular, "boxes", "box"},
		{Singular, "statuses", "status"},
		{Singular, "people", "person"},
		{Singular, "blog_posts", "blog_post"},
		{Singular, "BlogPosts", "BlogPost"},
		{Singular, "address", "address"},
		{Singular, "status", "status"},
	}
	for _, c := range cases {
		if got := c.fn(c.in); got != c.want {
			t.Errorf("(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
