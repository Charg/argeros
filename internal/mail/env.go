package mail

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
)

// DevFrom is the log mailer's sender when MAIL_FROM is unset.
const DevFrom = "argeros.net <site@localhost>"

// FromEnv returns the mailer the environment configures: SMTP when SMTP_HOST is set (with
// SMTP_PORT, default 587; SMTP_USERNAME; SMTP_PASSWORD; MAIL_FROM, required), Log otherwise.
// Port 465 uses implicit TLS, any other STARTTLS.
func FromEnv(getenv func(string) string, logger *slog.Logger) (Mailer, error) {
	host := getenv("SMTP_HOST")
	fromEnv := getenv("MAIL_FROM")
	if host == "" {
		if fromEnv == "" {
			fromEnv = DevFrom
		}
		from, err := parseAddress("MAIL_FROM", fromEnv)
		if err != nil {
			return nil, err
		}
		return &Log{Logger: logger, From: from}, nil
	}

	if fromEnv == "" {
		return nil, errors.New("mail: SMTP_HOST is set but MAIL_FROM isn't")
	}
	from, err := parseAddress("MAIL_FROM", fromEnv)
	if err != nil {
		return nil, err
	}
	port := 587
	if p := getenv("SMTP_PORT"); p != "" {
		if port, err = strconv.Atoi(p); err != nil || port <= 0 || port > 65535 {
			return nil, fmt.Errorf("mail: SMTP_PORT %q", p)
		}
	}
	user, pass := getenv("SMTP_USERNAME"), getenv("SMTP_PASSWORD")
	if (user == "") != (pass == "") {
		return nil, errors.New("mail: set both SMTP_USERNAME and SMTP_PASSWORD, or neither")
	}
	return &SMTP{
		Host:        host,
		Port:        port,
		ImplicitTLS: port == 465,
		Username:    user,
		Password:    pass,
		From:        from,
	}, nil
}
