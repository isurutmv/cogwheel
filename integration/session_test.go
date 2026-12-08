package integration

import (
	"context"
	"testing"
	"time"

	"github.com/isurutmv/cogwheel/database"
	"github.com/isurutmv/cogwheel/database/schema"
	"github.com/isurutmv/cogwheel/session"
)

func TestDatabaseSessionStore(t *testing.T) {
	each(t, func(t *testing.T, ctx context.Context, db *database.DB) {
		s := fresh(t, ctx, db)
		must(t, s.Create("sessions", func(t *schema.Blueprint) {
			t.String("id").Primary()
			t.LongText("payload")
			t.BigInteger("last_activity").Index()
		}))
		store := session.NewDatabaseStore(func() (*database.DB, error) { return db, nil }, "sessions", time.Hour)
		id := "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567ABCDEFGH"
		data, err := store.Read(ctx, id)
		if err != nil || data != nil {
			t.Fatalf("missing session: %q %v", data, err)
		}
		must(t, store.Write(ctx, id, []byte(`{"a":1}`), time.Hour))
		must(t, store.Write(ctx, id, []byte(`{"a":2}`), time.Hour)) // upsert
		data, err = store.Read(ctx, id)
		if err != nil || string(data) != `{"a":2}` {
			t.Errorf("read = %q %v", data, err)
		}
		must(t, store.Touch(ctx, id))

		// Expired sessions are invisible and garbage-collected.
		_, err = db.Table("sessions").Where("id", id).Update(ctx, database.Map{"last_activity": time.Now().Add(-2 * time.Hour).Unix()})
		must(t, err)
		if data, _ := store.Read(ctx, id); data != nil {
			t.Error("expired session returned")
		}
		must(t, store.GC(ctx, time.Hour))
		n, _ := db.Table("sessions").Count(ctx)
		if n != 0 {
			t.Errorf("GC left %d rows", n)
		}
		must(t, store.Write(ctx, id, []byte(`{}`), time.Hour))
		must(t, store.Destroy(ctx, id))
		n, _ = db.Table("sessions").Count(ctx)
		if n != 0 {
			t.Errorf("destroy left %d rows", n)
		}
	})
}
