# Mail

The `mail` package sends email through SMTP, Amazon SES, Mailgun, Postmark or
Resend, renders bodies from your view templates, and sends from a queue so
requests don't wait for the mail server.

```go
err := mail.Send(ctx, &mail.Message{
	To:      []mail.Address{mail.Addr(user.Email, user.Name)},
	Subject: "Welcome to Acme",
	View:    "emails/welcome",
	Data:    map[string]any{"user": user},
})
```

## Messages

```go
msg := &mail.Message{
	From:    mail.Addr("billing@acme.test", "Acme Billing"), // default: MAIL_FROM_ADDRESS
	To:      []mail.Address{mail.Addr("ann@example.com", "Ann Lee")},
	Cc:      []mail.Address{...},
	Bcc:     []mail.Address{...},
	ReplyTo: []mail.Address{mail.Addr("support@acme.test")},
	Subject: "Your invoice",
	View:    "emails/invoice",   // or HTML: "<p>...</p>"
	Data:    map[string]any{"invoice": inv},
	Text:    "",                 // made from the HTML when empty
	Headers: map[string]string{"X-Entity-Ref-ID": inv.Number},
	Tags:    []string{"invoice"},
	Mailer:  "postmark",         // default: MAIL_MAILER
}
msg.Attach("invoice.pdf", pdfBytes)
```

`View` renders a template from `resources/views` with the same engine as pages,
so layouts, partials and helpers work. New projects include
`resources/views/layouts/email.html`, a responsive email layout, and
`components/email-button` for templates to use; the auth emails in
`resources/views/emails` show how. The plain-text version is made from the HTML (links keep their
addresses) unless you set `Text`.

Inline images: add an attachment with `Inline: true` and a `ContentID`, and
reference it as `<img src="cid:logo">`.

## Queued mail

```go
err := mail.Queue(ctx, msg)
err = mail.Queue(ctx, msg, queue.OnQueue("emails"), queue.Delay(time.Minute))
```

The message is rendered now and stored with the job, so the worker doesn't need
the data it was made from. Sending is retried 3 times (after 10 seconds and a
minute) before the job fails.

## Mailers

`config/mail.go` lists the mailers; `MAIL_MAILER` picks the default:

| Transport | Settings |
|---|---|
| `smtp` | `MAIL_HOST`, `MAIL_PORT` (587), `MAIL_USERNAME`, `MAIL_PASSWORD`, `MAIL_ENCRYPTION` (`starttls` upgrades when offered, `tls` for port 465, `none`) |
| `ses` | `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_DEFAULT_REGION`; uses the SES v2 API |
| `mailgun` | `MAILGUN_DOMAIN`, `MAILGUN_SECRET`, `MAILGUN_ENDPOINT` (`https://api.eu.mailgun.net` in the EU) |
| `postmark` | `POSTMARK_TOKEN`, `POSTMARK_MESSAGE_STREAM` |
| `resend` | `RESEND_KEY` |
| `preview` | writes messages to `storage/framework/mail`; see below |
| `log` | writes messages to the log |
| `failover` | tries other mailers in order: `Mailers: []string{"postmark", "ses"}` |

The API transports need no SDK: they call the providers' HTTP APIs (SES with
AWS Signature V4).

## Previewing mail locally

New projects default to `MAIL_MAILER=preview` in development. Every message is
saved, and `http://localhost:8000/_cogwheel/mail` lists them: open one to see its
headers, HTML and text versions, or download the `.eml`. The page only exists
when `APP_ENV=local`.

## Tests

The `array` transport keeps messages in memory:

```go
arr := &mail.Array{}
mail.Use(mail.NewManager(cfg, mail.WithTransport("default", arr)))
// ... run the code ...
sent := arr.Sent()
```
