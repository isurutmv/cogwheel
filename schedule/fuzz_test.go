package schedule

import (
	"testing"
	"time"
)

// FuzzParseCron parses arbitrary cron expressions; accepted ones must give a
// next run time without hanging.
func FuzzParseCron(f *testing.F) {
	for _, s := range []string{"* * * * *", "*/5 9-17 * * 1-5", "0 0 1 1 *", "0 0 31 2 *", "60 * * * *", "*/0 * * * *", "1-2-3 * * * *", "@daily", ""} {
		f.Add(s)
	}
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, expr string) {
		c, err := ParseCron(expr)
		if err != nil {
			return
		}
		_ = c.Matches(from)
		_ = c.Next(from)
	})
}
