package mail

import (
	"context"
	"log/slog"
	"net/mail"
	"time"
)

// Log writes each message to the log instead of sending it: for local development, where no
// SMTP server is configured.
type Log struct {
	Logger *slog.Logger
	// From is the sender when a message has none.
	From *mail.Address
}

// Send logs m. It rejects what SMTP would reject.
func (l *Log) Send(ctx context.Context, m Message) error {
	env, err := render(m, l.From, time.Now())
	if err != nil {
		return err
	}
	to := make([]string, len(env.to))
	for i, a := range env.to {
		to[i] = a.String()
	}
	attachments := make([]string, len(m.Attachments))
	for i, a := range m.Attachments {
		attachments[i] = a.Filename
	}
	l.Logger.InfoContext(ctx, "mail not sent (no SMTP_HOST)",
		"from", env.from.String(),
		"to", to,
		"reply_to", m.ReplyTo,
		"subject", m.Subject,
		"text", m.Text,
		"html_bytes", len(m.HTML),
		"attachments", attachments,
	)
	return nil
}
