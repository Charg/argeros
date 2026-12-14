package mail

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestFromEnvWithoutSMTPHostLogs(t *testing.T) {
	var buf bytes.Buffer
	m, err := FromEnv(env(nil), slog.New(slog.NewJSONHandler(&buf, nil)))
	if err != nil {
		t.Fatal(err)
	}
	l, ok := m.(*Log)
	if !ok {
		t.Fatalf("got %T, want *Log", m)
	}
	if l.From.Address != "site@localhost" {
		t.Errorf("From %v", l.From)
	}
	if err := m.Send(context.Background(), Message{To: []string{"a@example.com"}, Subject: "Hello there", Text: "t"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Hello there") {
		t.Errorf("log %q lacks the subject", buf.String())
	}
}

func TestFromEnvSMTP(t *testing.T) {
	m, err := FromEnv(env(map[string]string{
		"SMTP_HOST":     "smtp.protonmail.ch",
		"SMTP_USERNAME": "events@argeros.net",
		"SMTP_PASSWORD": fakePassword,
		"MAIL_FROM":     "argeros.net <events@argeros.net>",
	}), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	s, ok := m.(*SMTP)
	if !ok {
		t.Fatalf("got %T, want *SMTP", m)
	}
	if s.Host != "smtp.protonmail.ch" || s.Port != 587 || s.ImplicitTLS || s.From.Address != "events@argeros.net" {
		t.Errorf("%+v", s)
	}

	m, err = FromEnv(env(map[string]string{"SMTP_HOST": "h", "SMTP_PORT": "465", "MAIL_FROM": "a@b.c"}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := m.(*SMTP); s.Port != 465 || !s.ImplicitTLS {
		t.Errorf("port 465: %+v", s)
	}
}

func TestFromEnvRejects(t *testing.T) {
	for name, vars := range map[string]map[string]string{
		"no MAIL_FROM":      {"SMTP_HOST": "h"},
		"bad MAIL_FROM":     {"SMTP_HOST": "h", "MAIL_FROM": "nope"},
		"bad port":          {"SMTP_HOST": "h", "MAIL_FROM": "a@b.c", "SMTP_PORT": "smtp"},
		"username only":     {"SMTP_HOST": "h", "MAIL_FROM": "a@b.c", "SMTP_USERNAME": "u"},
		"bad dev MAIL_FROM": {"MAIL_FROM": "nope"},
	} {
		if _, err := FromEnv(env(vars), nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
