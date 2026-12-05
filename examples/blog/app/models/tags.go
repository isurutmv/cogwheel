package models

import (
	"context"
	"strings"
)

// SyncTags links post to exactly the named tags, creating missing ones.
func SyncTags(ctx context.Context, post *Post, names []string) error {
	var ids []int64
	for _, name := range names {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		tag, err := Tags.FirstOrCreate(ctx, Tag{Name: name}, Tags.Name)
		if err != nil {
			return err
		}
		ids = append(ids, tag.ID)
	}
	return Posts.Tags.Sync(ctx, post, ids)
}

// TagNames returns a post's tag names joined with commas, for forms.
func TagNames(post *Post) string {
	names := make([]string, len(post.Tags))
	for i, t := range post.Tags {
		names[i] = t.Name
	}
	return strings.Join(names, ", ")
}
