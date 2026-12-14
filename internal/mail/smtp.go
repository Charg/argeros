package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"time"
)

// SMTP sends mail through an SMTP submission server, always over TLS: implicit TLS (port 465)
// or STARTTLS (587). It refuses a server that offers neither.
type SMTP struct {
	Host string
	Port int
	// ImplicitTLS connects over TLS from the start (port 465); otherwise the server must offer
	// STARTTLS.
	ImplicitTLS bool
	// Username and Password log in with AUTH PLAIN; empty Username skips it.
	Username, Password string
	// From is the sender when a message has none (MAIL_FROM).
	From *mail.Address
	// TLSConfig verifies the server; nil uses the system roots. ServerName is always Host.
	TLSConfig *tls.Config
	// Timeout bounds one Send when ctx has no earlier deadline; zero means a minute.
	Timeout time.Duration
}

// Send delivers m.
func (s *SMTP) Send(ctx context.Context, m Message) error {
	env, err := render(m, s.From, time.Now())
	if err != nil {
		return err
	}
	if err := s.send(ctx, env); err != nil {
		return fmt.Errorf("mail: smtp %s:%d: %w", s.Host, s.Port, err)
	}
	return nil
}

func (s *SMTP) send(ctx context.Context, env *envelope) error {
	timeout := s.Timeout
	if timeout == 0 {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var tlsConfig *tls.Config
	if s.TLSConfig != nil {
		tlsConfig = s.TLSConfig.Clone()
	} else {
		tlsConfig = &tls.Config{}
	}
	tlsConfig.ServerName = s.Host
	tlsConfig.MinVersion = max(tlsConfig.MinVersion, tls.VersionTLS12)

	addr := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	dialer := &net.Dialer{}
	var conn net.Conn
	var err error
	if s.ImplicitTLS {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsConfig}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer func() { _ = c.Close() }()

	if !s.ImplicitTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("the server doesn't offer STARTTLS: refusing to send in the clear")
		}
		if err := c.StartTLS(tlsConfig); err != nil {
			return err
		}
	}
	if s.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", s.Username, s.Password, s.Host)); err != nil {
			return err
		}
	}
	if err := c.Mail(env.from.Address); err != nil {
		return err
	}
	for _, to := range env.to {
		if err := c.Rcpt(to.Address); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(env.data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
