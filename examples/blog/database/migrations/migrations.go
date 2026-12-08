// Package migrations holds the database migrations. `cogwheel make:migration`
// creates new ones and registers them below.
package migrations

import "github.com/isurutmv/cogwheel/database/migrate"

// All returns every migration. They run in name order; run them with
// `cogwheel migrate`.
func All() []migrate.Entry {
	return []migrate.Entry{
		{Name: "0001_01_01_000000_create_users_table", Migration: CreateUsersTable{}},
		{Name: "0001_01_01_000001_create_personal_access_tokens_table", Migration: CreatePersonalAccessTokensTable{}},
		{Name: "0001_01_01_000002_create_jobs_table", Migration: CreateJobsTable{}},
		{Name: "0001_01_01_000003_create_cache_table", Migration: CreateCacheTable{}},
		{Name: "0001_01_01_000004_create_notifications_table", Migration: CreateNotificationsTable{}},
		{Name: "2026_12_05_145935_create_posts_table", Migration: CreatePostsTable{}},
		{Name: "2026_12_05_145936_create_comments_table", Migration: CreateCommentsTable{}},
		{Name: "2026_12_05_145937_create_tags_table", Migration: CreateTagsTable{}},
		{Name: "2026_12_05_145938_create_post_tag_table", Migration: CreatePostTagTable{}},
		{Name: "2026_12_08_141957_add_is_admin_to_users_table", Migration: AddIsAdminToUsersTable{}},
		// cogwheel:migrations
	}
}
