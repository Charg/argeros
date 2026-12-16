package events

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	netmail "net/mail"
	"strings"

	"argeros.net/internal/mail"
)

// email is one email from the events app: to a friend (someone who asked to come) or to a host.
// It is sent as plain text with a simple HTML version.
type email struct {
	To      string
	ReplyTo string
	Subject string
	// Paragraphs are the body, before the facts.
	Paragraphs []string
	// Facts are labelled lines: the event's time, venue, meeting details.
	Facts []fact
	// Button is the one thing to do, if any: confirm, open the inbox.
	Button *emailLink
	// Manage is the friend's manage page, "" for an email to a host.
	Manage string
	// Why says why they got it. Every email to a friend has one.
	Why         string
	Attachments []mail.Attachment
}

type fact struct{ Label, Value string }

type emailLink struct{ Text, URL string }

// address is "Name <email>", quoted as a header needs.
func address(name, addr string) string {
	return (&netmail.Address{Name: name, Address: addr}).String()
}

// oneLine is s with every run of white space (line breaks too) made one space, for a header.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

var emailHTML = template.Must(template.New("email").Parse(`<!doctype html>
<html lang="en">
<body style="margin:0;padding:24px;background:#f6ead3;color:#5a4232;font:16px/1.5 system-ui,sans-serif">
<div style="max-width:32rem;margin:0 auto">
{{- range .Paragraphs}}
<p>{{.}}</p>
{{- end}}
{{- with .Facts}}
<table role="presentation" style="border-collapse:collapse;margin:16px 0">
{{- range .}}
<tr><th style="text-align:left;vertical-align:top;padding:2px 12px 2px 0">{{.Label}}</th><td style="white-space:pre-line;padding:2px 0">{{.Value}}</td></tr>
{{- end}}
</table>
{{- end}}
{{- with .Button}}
<p><a href="{{.URL}}" style="display:inline-block;padding:10px 18px;border-radius:8px;background:#8a4b2a;color:#f6ead3;text-decoration:none;font-weight:bold">{{.Text}}</a></p>
{{- end}}
{{- with .Manage}}
<p><a href="{{.}}" style="color:#8a4b2a">Change or withdraw your request</a></p>
{{- end}}
{{- with .Why}}
<p style="font-size:13px;opacity:.8;border-top:1px solid #e0cfb0;padding-top:12px">{{.}}</p>
{{- end}}
</div>
</body>
</html>
`))

// message is e as a mail.Message.
func (e email) message() (mail.Message, error) {
	var text strings.Builder
	for _, p := range e.Paragraphs {
		text.WriteString(p + "\n\n")
	}
	for _, f := range e.Facts {
		if strings.Contains(f.Value, "\n") {
			text.WriteString(f.Label + ":\n  " + strings.ReplaceAll(f.Value, "\n", "\n  ") + "\n")
		} else {
			text.WriteString(f.Label + ": " + f.Value + "\n")
		}
	}
	if len(e.Facts) > 0 {
		text.WriteString("\n")
	}
	if e.Button != nil {
		text.WriteString(e.Button.Text + ": " + e.Button.URL + "\n\n")
	}
	if e.Manage != "" {
		text.WriteString("Change or withdraw your request: " + e.Manage + "\n\n")
	}
	if e.Why != "" {
		text.WriteString("-- \n" + e.Why + "\n")
	}
	var html bytes.Buffer
	if err := emailHTML.Execute(&html, e); err != nil {
		return mail.Message{}, err
	}
	return mail.Message{
		To:          []string{e.To},
		ReplyTo:     e.ReplyTo,
		Subject:     oneLine(e.Subject),
		Text:        text.String(),
		HTML:        html.String(),
		Attachments: e.Attachments,
	}, nil
}

// send sends e through the site's mailer.
func (a *App) send(ctx context.Context, e email) error {
	if a.deps.Mailer == nil {
		return errors.New("events: no mailer")
	}
	m, err := e.message()
	if err != nil {
		return err
	}
	return a.deps.Mailer.Send(ctx, m)
}

// eventFacts are an event's time and venue, for an email.
func (a *App) eventFacts(e Public) []fact {
	c := a.card(e)
	facts := []fact{{"When", c.When}}
	if e.VenueName != "" {
		where := e.VenueName
		if e.VenueAddress != "" {
			where += ", " + e.VenueAddress
		}
		facts = append(facts, fact{"Where", where})
	}
	return facts
}

// whyFriend is the line every email to a friend ends with.
func whyFriend(e Public) string {
	return "You got this because this address asked on argeros.net to come along to " + oneLine(e.Name()) +
		". Use the link above to change or withdraw that; if it wasn't you, ignore this email."
}

// confirmEmail asks a friend to confirm their request, with the link for token.
func (a *App) confirmEmail(e Public, q Request, token string) email {
	what := "tag along to"
	if q.Level == Interested {
		what = "hear about"
	}
	return email{
		To:      address(q.Name, q.Email),
		Subject: "Confirm: " + map[Level]string{TagAlong: "tag along to ", Interested: "interested in "}[q.Level] + e.Name(),
		Paragraphs: []string{
			"Hi " + q.Name + ",",
			"Please confirm you'd like to " + what + " " + e.Name() + ". Nothing happens until you do. The link works for 48 hours.",
		},
		Facts:  a.eventFacts(e),
		Button: &emailLink{Text: "Confirm", URL: a.absolute("/events/c/" + token)},
		Why: "You got this because this address was given on argeros.net to come along to " + oneLine(e.Name()) +
			". If it wasn't you, ignore this email and nothing happens.",
	}
}

// manageEmail sends a friend who asked again the link to their request.
func (a *App) manageEmail(e Public, q Request, token string) email {
	return email{
		To:      address(q.Name, q.Email),
		Subject: "Your request for " + e.Name(),
		Paragraphs: []string{
			"Hi " + q.Name + ",",
			"You've already asked to come to " + e.Name() + ". To change or withdraw your request, use the link below.",
		},
		Facts:  a.eventFacts(e),
		Manage: a.absolute("/events/r/" + token),
		Why:    whyFriend(e),
	}
}
