package config

import (
	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/mail"
)

// Mail lists the mailers; MAIL_MAILER picks the default. "preview" saves
// messages for http://localhost:8000/_cogwheel/mail; "log" writes them to the log.
func Mail() mail.Config {
	return mail.Config{
		Default: env.String("MAIL_MAILER", "log"),
		From:    mail.Addr(env.String("MAIL_FROM_ADDRESS", "hello@example.com"), env.String("MAIL_FROM_NAME", "Blog")),
		Mailers: map[string]mail.MailerConfig{
			"smtp": {
				Transport:  "smtp",
				Host:       env.String("MAIL_HOST", "127.0.0.1"),
				Port:       env.Int("MAIL_PORT", 587),
				Username:   env.String("MAIL_USERNAME", ""),
				Password:   env.String("MAIL_PASSWORD", ""),
				Encryption: env.String("MAIL_ENCRYPTION", "starttls"),
			},
			"ses": {
				Transport: "ses",
				Key:       env.String("AWS_ACCESS_KEY_ID", ""),
				Secret:    env.String("AWS_SECRET_ACCESS_KEY", ""),
				Region:    env.String("AWS_DEFAULT_REGION", "us-east-1"),
			},
			"mailgun": {
				Transport: "mailgun",
				Domain:    env.String("MAILGUN_DOMAIN", ""),
				Key:       env.String("MAILGUN_SECRET", ""),
				Endpoint:  env.String("MAILGUN_ENDPOINT", ""),
			},
			"postmark": {
				Transport:     "postmark",
				Token:         env.String("POSTMARK_TOKEN", ""),
				MessageStream: env.String("POSTMARK_MESSAGE_STREAM", ""),
			},
			"resend":  {Transport: "resend", Key: env.String("RESEND_KEY", "")},
			"preview": {Transport: "preview", Path: "storage/framework/mail"},
			"log":     {Transport: "log"},
			"array":   {Transport: "array"},
		},
	}
}
