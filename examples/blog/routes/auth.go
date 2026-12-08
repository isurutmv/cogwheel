package routes

import (
	"github.com/isurutmv/cogwheel/auth"
	"github.com/isurutmv/cogwheel/http"
	"github.com/isurutmv/cogwheel/ratelimit"

	"github.com/isurutmv/cogwheel/examples/blog/app/http/controllers"
)

// Auth registers the pages for logging in, registering, resetting passwords and
// verifying email addresses, and the dashboard behind them. `cogwheel make:auth`
// created it; change anything you like.
func Auth(r *http.Router) {
	login := controllers.LoginController{}
	register := controllers.RegisterController{}
	password := controllers.PasswordResetController{}
	verify := controllers.EmailVerificationController{}
	sixPerMinute := ratelimit.PerMinute(6)

	guest := r.Middleware(auth.Guest("/dashboard"))
	guest.Get("/register", register.Show).Name("register")
	guest.Post("/register", register.Store)
	guest.Get("/login", login.Show).Name("login")
	guest.Post("/login", login.Store) // throttled per email address in the controller
	guest.Get("/forgot-password", password.Request).Name("password.request")
	guest.Middleware(ratelimit.Middleware("password-email", sixPerMinute)).
		Post("/forgot-password", password.Email).Name("password.email")
	guest.Get("/reset-password/{token}", password.Reset).Name("password.reset")
	guest.Post("/reset-password", password.Store).Name("password.store")

	user := r.Middleware(auth.Authenticate())
	user.Post("/logout", login.Destroy).Name("logout")
	user.Get("/verify-email", verify.Notice).Name("verification.notice")
	user.Middleware(ratelimit.Middleware("verification-send", sixPerMinute)).
		Post("/email/verification-notification", verify.Send).Name("verification.send")
	user.Middleware(auth.ValidSignature(), ratelimit.Middleware("verification-verify", sixPerMinute)).
		Get("/verify-email/{id}/{hash}", verify.Verify).Name("verification.verify")

	r.Middleware(auth.Authenticate(), auth.Verified()).
		Get("/dashboard", controllers.DashboardController{}.Show).Name("dashboard")
}
