// Package mail sends the site's email: over SMTP in production (SMTP), or into the log when no
// SMTP server is configured (Log). FromEnv picks one.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"slices"
	"strings"
	"time"
)

// Mailer sends email.
type Mailer interface {
	Send(ctx context.Context, m Message) error
}

// Message is one email.
type Message struct {
	// From is the sender ("Name <addr>" or a bare address); empty uses the mailer's (MAIL_FROM).
	From string
	// To are the recipients, each "Name <addr>" or a bare address.
	To      []string
	ReplyTo string
	Subject string
	// Text is the plain-text body, always sent.
	Text string
	// HTML is an optional HTML alternative to Text.
	HTML        string
	Attachments []Attachment
}

// Attachment is a file sent with a message, such as an invite.ics.
type Attachment struct {
	Filename string
	// ContentType is the attachment's media type, e.g. "text/calendar; charset=utf-8; method=REQUEST".
	ContentType string
	Data        []byte
}

// envelope is a message ready for SMTP.
type envelope struct {
	from *mail.Address
	to   []*mail.Address
	data []byte
}

func parseAddress(field, s string) (*mail.Address, error) {
	a, err := mail.ParseAddress(s)
	if err != nil {
		return nil, fmt.Errorf("mail: %s %q: %w", field, s, err)
	}
	return a, nil
}

// render builds m as an RFC 5322 message with CRLF line endings: text/plain, or
// multipart/alternative when it has HTML, inside multipart/mixed when it has attachments.
func render(m Message, defaultFrom *mail.Address, now time.Time) (*envelope, error) {
	from := defaultFrom
	if m.From != "" {
		var err error
		if from, err = parseAddress("from", m.From); err != nil {
			return nil, err
		}
	}
	if from == nil {
		return nil, errors.New("mail: no sender")
	}
	if len(m.To) == 0 {
		return nil, errors.New("mail: no recipients")
	}
	env := &envelope{from: from}
	for _, s := range m.To {
		a, err := parseAddress("to", s)
		if err != nil {
			return nil, err
		}
		env.to = append(env.to, a)
	}
	var replyTo *mail.Address
	if m.ReplyTo != "" {
		var err error
		if replyTo, err = parseAddress("reply-to", m.ReplyTo); err != nil {
			return nil, err
		}
	}
	if strings.ContainsAny(m.Subject, "\r\n") {
		return nil, errors.New("mail: subject has a line break")
	}

	body := textPart("text/plain; charset=utf-8", m.Text)
	if m.HTML != "" {
		var err error
		body, err = multipartOf("alternative", body, textPart("text/html; charset=utf-8", m.HTML))
		if err != nil {
			return nil, err
		}
	}
	if len(m.Attachments) > 0 {
		parts := []part{body}
		for _, a := range m.Attachments {
			p, err := attachmentPart(a)
			if err != nil {
				return nil, err
			}
			parts = append(parts, p)
		}
		var err error
		if body, err = multipartOf("mixed", parts...); err != nil {
			return nil, err
		}
	}

	id, err := messageID(from)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	header := func(k, v string) { fmt.Fprintf(&buf, "%s: %s\r\n", k, v) }
	header("From", from.String())
	to := make([]string, len(env.to))
	for i, a := range env.to {
		to[i] = a.String()
	}
	header("To", strings.Join(to, ", "))
	if replyTo != nil {
		header("Reply-To", replyTo.String())
	}
	header("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	header("Date", now.Format(time.RFC1123Z))
	header("Message-ID", id)
	header("MIME-Version", "1.0")
	writeHeader(&buf, body.header)
	buf.WriteString("\r\n")
	buf.Write(body.body)
	env.data = buf.Bytes()
	return env, nil
}

type part struct {
	header textproto.MIMEHeader
	body   []byte
}

func writeHeader(buf *bytes.Buffer, h textproto.MIMEHeader) {
	for _, k := range slices.Sorted(func(yield func(string) bool) {
		for k := range h {
			if !yield(k) {
				return
			}
		}
	}) {
		for _, v := range h[k] {
			fmt.Fprintf(buf, "%s: %s\r\n", k, v)
		}
	}
}

func textPart(contentType, s string) part {
	var buf bytes.Buffer
	w := quotedprintable.NewWriter(&buf) // turns line breaks into CRLF
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return part{
		header: textproto.MIMEHeader{
			"Content-Type":              {contentType},
			"Content-Transfer-Encoding": {"quoted-printable"},
		},
		body: buf.Bytes(),
	}
}

func attachmentPart(a Attachment) (part, error) {
	if a.Filename == "" || strings.ContainsAny(a.Filename, "/\\") {
		return part{}, fmt.Errorf("mail: attachment filename %q", a.Filename)
	}
	mediaType, params, err := mime.ParseMediaType(a.ContentType)
	if err != nil {
		return part{}, fmt.Errorf("mail: attachment %s: content type %q: %w", a.Filename, a.ContentType, err)
	}
	params["name"] = a.Filename
	encoded := base64.StdEncoding.EncodeToString(a.Data)
	var buf bytes.Buffer
	for len(encoded) > 76 {
		buf.WriteString(encoded[:76] + "\r\n")
		encoded = encoded[76:]
	}
	buf.WriteString(encoded + "\r\n")
	return part{
		header: textproto.MIMEHeader{
			"Content-Type":              {mime.FormatMediaType(mediaType, params)},
			"Content-Disposition":       {mime.FormatMediaType("attachment", map[string]string{"filename": a.Filename})},
			"Content-Transfer-Encoding": {"base64"},
		},
		body: buf.Bytes(),
	}, nil
}

func multipartOf(subtype string, parts ...part) (part, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, p := range parts {
		pw, err := w.CreatePart(p.header)
		if err != nil {
			return part{}, err
		}
		if _, err := pw.Write(p.body); err != nil {
			return part{}, err
		}
	}
	if err := w.Close(); err != nil {
		return part{}, err
	}
	return part{
		header: textproto.MIMEHeader{
			"Content-Type": {mime.FormatMediaType("multipart/"+subtype, map[string]string{"boundary": w.Boundary()})},
		},
		body: buf.Bytes(),
	}, nil
}

// messageID is a random id at the sender's domain.
func messageID(from *mail.Address) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	domain := "localhost"
	if at := strings.LastIndexByte(from.Address, '@'); at >= 0 {
		domain = from.Address[at+1:]
	}
	return "<" + hex.EncodeToString(b[:]) + "@" + domain + ">", nil
}
