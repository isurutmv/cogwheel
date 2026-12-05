package integration

import (
	"context"
	"testing"

	"github.com/isurutmv/torque/cache"
	"github.com/isurutmv/torque/cache/cachetest"
	"github.com/isurutmv/torque/database"
	"github.com/isurutmv/torque/database/schema"
)

func TestDatabaseCacheStore(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		s := fresh(t, ctx, db)
		// The table torque make:cache-table creates.
		must(t, s.Create("cache", func(t *schema.Blueprint) {
			t.String("key").Primary()
			t.MediumText("value")
			t.BigInteger("expiration").Index()
		}))
		cachetest.Run(t, cache.NewDatabaseStore(func() (*database.DB, error) { return db, nil }, ""))
	})
}
