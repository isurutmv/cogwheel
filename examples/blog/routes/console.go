package routes

import "github.com/isurutmv/cogwheel/schedule"

// Schedule lists the scheduled tasks. In production run `./app schedule:run`
// every minute from cron, or keep `./app schedule:work` running; `cogwheel dev`
// runs the scheduler for you.
//
//	s.Command("inspire").Hourly()
//	s.Job(&jobs.PruneOldUploads{}).Daily().At("03:00")
//	s.Call("refresh rates", rates.Refresh).EveryFifteenMinutes().WithoutOverlapping()
func Schedule(s *schedule.Schedule) {
	s.Command("blog:report").DailyAt("08:00").Describe("Email yesterday's numbers").OnOneServer()
}
