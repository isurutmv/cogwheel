package config

import (
	"time"

	"github.com/isurutmv/cogwheel/env"
)

// AuthConfig configures authentication.
type AuthConfig struct {
	// RememberLifetime is how long "remember me" keeps users logged in.
	RememberLifetime time.Duration
	// PasswordResetExpiry is how long a reset link works, and
	// PasswordResetThrottle how often one can be requested.
	PasswordResetExpiry   time.Duration
	PasswordResetThrottle time.Duration
	// VerificationExpiry is how long an email verification link works.
	VerificationExpiry time.Duration
	// JWTTTL is how long JWTs issued by the "jwt" guard last.
	JWTTTL time.Duration
}

// Auth returns the authentication settings.
func Auth() AuthConfig {
	return AuthConfig{
		RememberLifetime:      time.Duration(env.Int("AUTH_REMEMBER_DAYS", 400)) * 24 * time.Hour,
		PasswordResetExpiry:   time.Duration(env.Int("AUTH_PASSWORD_RESET_EXPIRE", 60)) * time.Minute,
		PasswordResetThrottle: time.Duration(env.Int("AUTH_PASSWORD_RESET_THROTTLE", 60)) * time.Second,
		VerificationExpiry:    time.Duration(env.Int("AUTH_VERIFICATION_EXPIRE", 60)) * time.Minute,
		JWTTTL:                time.Duration(env.Int("AUTH_JWT_TTL", 60)) * time.Minute,
	}
}
