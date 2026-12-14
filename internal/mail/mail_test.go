package mail

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"regexp"
	"strings"
	"testing"
	"time"
)

var ics = []byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:REQUEST\r\n" + strings.Repeat("X-PAD:"+strings.Repeat("a", 60)+"\r\n", 4) + "END:VCALENDAR\r\n")

func fullMessage() Message {
	return Message{
		To:      []string{"Grace <grace@example.com>", "milk@example.com"},
		ReplyTo: "Chris <chris@example.com>",
		Subject: "Dinner on Friday ☕",
		Text:    "Come over at seven.\nBring the dog.",
		HTML:    "<p>Come over at <b>seven</b>.</p>",
		Attachments: []Attachment{{
			Filename:    "invite.ics",
			ContentType: "text/calendar; charset=utf-8; method=REQUEST",
			Data:        ics,
		}},
	}
}

func readPart(t *testing.T, p *multipart.Part) string {
	t.Helper()
	b, err := io.ReadAll(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRenderStructure(t *testing.T) {
	from := &mail.Address{Name: "argeros.net", Address: "events@argeros.net"}
	now := time.Date(2026, 12, 13, 18, 30, 0, 0, time.UTC)
	env, err := render(fullMessage(), from, now)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(bytes.ReplaceAll(env.data, []byte("\r\n"), nil), []byte("\n")) {
		t.Error("message has a bare LF")
	}
	if env.from.Address != "events@argeros.net" || len(env.to) != 2 || env.to[1].Address != "milk@example.com" {
		t.Errorf("envelope from %v to %v", env.from, env.to)
	}

	msg, err := mail.ReadMessage(bytes.NewReader(env.data))
	if err != nil {
		t.Fatal(err)
	}
	h := msg.Header
	if got := h.Get("From"); got != `"argeros.net" <events@argeros.net>` {
		t.Errorf("From %q", got)
	}
	if to, err := h.AddressList("To"); err != nil || len(to) != 2 || to[0].Name != "Grace" {
		t.Errorf("To %v, %v", to, err)
	}
	if got := h.Get("Reply-To"); got != `"Chris" <chris@example.com>` {
		t.Errorf("Reply-To %q", got)
	}
	if subj, err := new(mime.WordDecoder).DecodeHeader(h.Get("Subject")); err != nil || subj != "Dinner on Friday ☕" {
		t.Errorf("Subject %q (%q), %v", subj, h.Get("Subject"), err)
	}
	if date, err := h.Date(); err != nil || !date.Equal(now) {
		t.Errorf("Date %v, %v", date, err)
	}
	if id := h.Get("Message-ID"); !regexp.MustCompile(`^<[0-9a-f]{32}@argeros\.net>$`).MatchString(id) {
		t.Errorf("Message-ID %q", id)
	}
	if h.Get("MIME-Version") != "1.0" {
		t.Errorf("MIME-Version %q", h.Get("MIME-Version"))
	}

	// multipart/mixed: [multipart/alternative: [text/plain, text/html], text/calendar]
	mediaType, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || mediaType != "multipart/mixed" {
		t.Fatalf("Content-Type %q, %v", h.Get("Content-Type"), err)
	}
	mixed := multipart.NewReader(msg.Body, params["boundary"])

	alt, err := mixed.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	mediaType, params, err = mime.ParseMediaType(alt.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" {
		t.Fatalf("first part %q, %v", alt.Header.Get("Content-Type"), err)
	}
	altReader := multipart.NewReader(alt, params["boundary"])
	for _, want := range []struct{ contentType, body string }{
		{"text/plain; charset=utf-8", "Come over at seven.\r\nBring the dog."},
		{"text/html; charset=utf-8", "<p>Come over at <b>seven</b>.</p>"},
	} {
		p, err := altReader.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		if got := p.Header.Get("Content-Type"); got != want.contentType {
			t.Errorf("alternative part: Content-Type %q, want %q", got, want.contentType)
		}
		// multipart.Reader decodes quoted-printable and drops the header.
		if got := readPart(t, p); got != want.body {
			t.Errorf("%s body %q, want %q", want.contentType, got, want.body)
		}
	}
	if _, err := altReader.NextPart(); err != io.EOF {
		t.Errorf("more than two alternatives: %v", err)
	}

	att, err := mixed.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if mediaType, params, err := mime.ParseMediaType(att.Header.Get("Content-Type")); err != nil ||
		mediaType != "text/calendar" || params["method"] != "REQUEST" || params["name"] != "invite.ics" {
		t.Errorf("attachment Content-Type %q, %v", att.Header.Get("Content-Type"), err)
	}
	if att.FileName() != "invite.ics" {
		t.Errorf("attachment filename %q", att.FileName())
	}
	if !strings.HasPrefix(att.Header.Get("Content-Disposition"), "attachment") {
		t.Errorf("Content-Disposition %q", att.Header.Get("Content-Disposition"))
	}
	if att.Header.Get("Content-Transfer-Encoding") != "base64" {
		t.Errorf("Content-Transfer-Encoding %q", att.Header.Get("Content-Transfer-Encoding"))
	}
	raw := readPart(t, att)
	for line := range strings.SplitSeq(strings.TrimSuffix(raw, "\r\n"), "\r\n") {
		if len(line) > 76 {
			t.Errorf("base64 line of %d characters", len(line))
		}
	}
	if got, err := io.ReadAll(base64Decoder(raw)); err != nil || !bytes.Equal(got, ics) {
		t.Errorf("attachment round trip: %q, %v", got, err)
	}
	if _, err := mixed.NextPart(); err != io.EOF {
		t.Errorf("more than two mixed parts: %v", err)
	}
}

func TestRenderTextOnly(t *testing.T) {
	env, err := render(Message{From: "site@argeros.net", To: []string{"a@example.com"}, Subject: "Hi", Text: "Hello"}, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(env.data))
	if err != nil {
		t.Fatal(err)
	}
	if got := msg.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type %q", got)
	}
	if msg.Header.Get("Reply-To") != "" {
		t.Error("Reply-To without one")
	}
}

func TestRenderRejects(t *testing.T) {
	from := &mail.Address{Address: "site@argeros.net"}
	ok := Message{To: []string{"a@example.com"}, Subject: "s", Text: "t"}
	for name, mutate := range map[string]func(*Message){
		"no recipients":       func(m *Message) { m.To = nil },
		"bad recipient":       func(m *Message) { m.To = []string{"not an address"} },
		"injected recipient":  func(m *Message) { m.To = []string{"a@example.com\r\nBcc: x@example.com"} },
		"subject line break":  func(m *Message) { m.Subject = "hi\r\nBcc: x@example.com" },
		"bad reply-to":        func(m *Message) { m.ReplyTo = "nope" },
		"attachment no name":  func(m *Message) { m.Attachments = []Attachment{{ContentType: "text/plain"}} },
		"attachment bad type": func(m *Message) { m.Attachments = []Attachment{{Filename: "a.txt", ContentType: "??"}} },
	} {
		m := ok
		mutate(&m)
		if _, err := render(m, from, time.Now()); err == nil {
			t.Errorf("%s: rendered", name)
		}
	}
	if _, err := render(ok, nil, time.Now()); err == nil {
		t.Error("rendered without a sender")
	}
}
