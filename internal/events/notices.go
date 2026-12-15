package events

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"argeros.net/internal/mail"
	"argeros.net/internal/site"
)

// ReminderHour is the hour of the day, in the site's zone, when approved tag-alongs of that day's
// events are reminded.
const ReminderHour = 8

// tick is how often Run looks for reminders to send.
const tick = time.Minute

// calendar is event e as an iCalendar file (RFC 5545) to publish: its UID is stable, so a
// calendar that has it updates it from a later one.
func (a *App) calendar(e Event, now time.Time) []byte {
	var b strings.Builder
	line := func(s string) {
		// Fold lines longer than 75 octets, never inside a character.
		for len(s) > 75 {
			cut := 75
			for cut > 0 && !utf8.RuneStart(s[cut]) {
				cut--
			}
			b.WriteString(s[:cut] + "\r\n")
			s = " " + s[cut:]
		}
		b.WriteString(s + "\r\n")
	}
	stamp := func(t time.Time) string { return t.UTC().Format("20060102T150405Z") }
	line("BEGIN:VCALENDAR")
	line("VERSION:2.0")
	line("PRODID:-//argeros.net//events//EN")
	line("CALSCALE:GREGORIAN")
	line("METHOD:PUBLISH")
	line("BEGIN:VEVENT")
	line("UID:" + a.uid(e.ID))
	line("DTSTAMP:" + stamp(now))
	line("DTSTART:" + stamp(e.Start))
	if !e.End.IsZero() {
		line("DTEND:" + stamp(e.End))
	}
	line("SUMMARY:" + icsText(e.Name()))
	if where := venue(e.Public); where != "" {
		line("LOCATION:" + icsText(where))
	}
	if e.MeetingDetails != "" {
		line("DESCRIPTION:" + icsText(e.MeetingDetails))
	}
	if u := a.absolute("/events/" + strconv.FormatInt(e.ID, 10)); u != "" {
		line("URL:" + u)
	}
	if e.Cancelled() {
		line("STATUS:CANCELLED")
	} else {
		line("STATUS:CONFIRMED")
	}
	line("END:VEVENT")
	line("END:VCALENDAR")
	return []byte(b.String())
}

// uid is event id's iCalendar UID.
func (a *App) uid(id int64) string {
	domain := "argeros.net"
	if a.deps.BaseURL != nil {
		domain = a.deps.BaseURL.Hostname()
	}
	return "event-" + strconv.FormatInt(id, 10) + "@" + domain
}

// icsText escapes s for an iCalendar TEXT value.
func icsText(s string) string {
	return strings.NewReplacer(`\`, `\\`, `;`, `\;`, `,`, `\,`, "\r\n", `\n`, "\n", `\n`, "\r", `\n`).Replace(s)
}

// venue is where an event is, in one line: "Mission Bowling, Vesterbrogade 1".
func venue(e Public) string {
	where := e.VenueName
	if e.VenueAddress != "" {
		if where != "" {
			where += ", "
		}
		where += e.VenueAddress
	}
	return where
}

func (a *App) invite(e Event) mail.Attachment {
	return mail.Attachment{
		Filename:    "invite.ics",
		ContentType: "text/calendar; charset=utf-8; method=PUBLISH",
		Data:        a.calendar(e, a.now()),
	}
}

// detailFacts are e's time, venue and meeting details, for someone who is tagging along.
func (a *App) detailFacts(e Event) []fact {
	facts := a.eventFacts(e.Public)
	if e.MeetingDetails != "" {
		facts = append(facts, fact{"Meeting details", e.MeetingDetails})
	}
	return facts
}

// friendEmail is an email to q's friend about e, with a fresh manage link.
func (a *App) friendEmail(ctx context.Context, e Public, q Request) (email, error) {
	token, err := a.repo.ManageToken(ctx, q.ID, a.now())
	if err != nil {
		return email{}, err
	}
	return email{
		To:     address(q.Name, q.Email),
		Manage: a.absolute("/events/r/" + token),
		Why:    whyFriend(e),
	}, nil
}

// replyTo is who a friend's reply about e reaches: the host who acted, or else e's first host.
func (a *App) replyTo(ctx context.Context, e Public, by site.Host) (string, error) {
	if by.Email != "" {
		return address(by.Name, by.Email), nil
	}
	hosts, err := a.repo.EventHosts(ctx, e.ID)
	if err != nil || len(hosts) == 0 {
		return "", err
	}
	return address(hosts[0].Name, hosts[0].Email), nil
}

// welcome tells a friend their tag-along is approved, by host by (or automatically, as a trusted
// friend): the meeting details, and the event for their calendar.
func (a *App) welcome(ctx context.Context, e Event, q Request, by site.Host) error {
	m, err := a.friendEmail(ctx, e.Public, q)
	if err != nil {
		return err
	}
	if m.ReplyTo, err = a.replyTo(ctx, e.Public, by); err != nil {
		return err
	}
	who := "You're"
	if by.Name != "" {
		who = by.Name + " says you're"
	}
	m.Subject = "You're tagging along to " + e.Name()
	m.Paragraphs = []string{
		"Hi " + q.Name + ",",
		who + " tagging along to " + e.Name() + "! Here are the details. The invite attached adds it to your calendar.",
	}
	m.Facts = a.detailFacts(e)
	m.Attachments = []mail.Attachment{a.invite(e)}
	return a.send(ctx, m)
}

// changes is what changed from old to e that people coming need to hear about: "time", "venue",
// "meeting details".
func changes(old, e Event) []string {
	var what []string
	if !old.Start.Equal(e.Start) || !old.End.Equal(e.End) {
		what = append(what, "time")
	}
	if old.VenueName != e.VenueName || old.VenueAddress != e.VenueAddress {
		what = append(what, "venue")
	}
	if old.MeetingDetails != e.MeetingDetails {
		what = append(what, "meeting details")
	}
	return what
}

// coming is everyone counted as coming to event id: approved tag-alongs and interested people.
func (a *App) coming(ctx context.Context, id int64) ([]Request, error) {
	all, err := a.repo.Requests(ctx, id)
	if err != nil {
		return nil, err
	}
	var list []Request
	for _, q := range all {
		if q.Coming() {
			list = append(list, q)
		}
	}
	return list, nil
}

// notifyChange tells the people coming to e what changed from old: tag-alongs get the meeting
// details and a new invite; interested people only hear of a new time or venue.
func (a *App) notifyChange(ctx context.Context, old, e Event, by site.Host) (int, error) {
	what := changes(old, e)
	if len(what) == 0 {
		return 0, nil
	}
	list, err := a.coming(ctx, e.ID)
	if err != nil {
		return 0, err
	}
	replyTo, err := a.replyTo(ctx, e.Public, by)
	if err != nil {
		return 0, err
	}
	var errs []error
	sent := 0
	for _, q := range list {
		m, err := a.friendEmail(ctx, e.Public, q)
		if err != nil {
			return sent, err
		}
		m.ReplyTo = replyTo
		m.Subject = "Changed: " + e.Name()
		said := what
		if q.Level == TagAlong {
			m.Facts = a.detailFacts(e)
			m.Attachments = []mail.Attachment{a.invite(e)}
		} else {
			said = without(what, "meeting details")
			if len(said) == 0 {
				continue
			}
			m.Facts = a.eventFacts(e.Public)
		}
		m.Paragraphs = []string{"Hi " + q.Name + ",", "The " + joinAnd(said) + " of " + e.Name() + " changed. Here's how it stands now."}
		if err := a.send(ctx, m); err != nil {
			errs = append(errs, err)
			continue
		}
		sent++
	}
	return sent, errors.Join(errs...)
}

func without(list []string, drop string) []string {
	var out []string
	for _, s := range list {
		if s != drop {
			out = append(out, s)
		}
	}
	return out
}

// joinAnd is "time", "time and venue", "time, venue and meeting details".
func joinAnd(list []string) string {
	if len(list) < 2 {
		return strings.Join(list, "")
	}
	return strings.Join(list[:len(list)-1], ", ") + " and " + list[len(list)-1]
}

// notifyCancel tells everyone coming to e that it is off.
func (a *App) notifyCancel(ctx context.Context, e Event, by site.Host) (int, error) {
	list, err := a.coming(ctx, e.ID)
	if err != nil {
		return 0, err
	}
	replyTo, err := a.replyTo(ctx, e.Public, by)
	if err != nil {
		return 0, err
	}
	var errs []error
	sent := 0
	for _, q := range list {
		m, err := a.friendEmail(ctx, e.Public, q)
		if err != nil {
			return sent, err
		}
		m.ReplyTo = replyTo
		m.Subject = "Cancelled: " + e.Name()
		m.Paragraphs = []string{"Hi " + q.Name + ",", "Sorry: " + e.Name() + " is cancelled."}
		m.Facts = a.eventFacts(e.Public)
		if q.Level == TagAlong {
			m.Attachments = []mail.Attachment{a.invite(e)} // STATUS:CANCELLED takes it off their calendar
		}
		if err := a.send(ctx, m); err != nil {
			errs = append(errs, err)
			continue
		}
		sent++
	}
	return sent, errors.Join(errs...)
}

// Run implements site.Runner: it sends the morning-of reminders, checking every minute until ctx
// ends. The site runs one replica, so each goes out once.
func (a *App) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		if err := a.remind(ctx); err != nil && ctx.Err() == nil {
			a.logger.ErrorContext(ctx, "sending reminders", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// remind sends, from ReminderHour on, a reminder to each approved tag-along of the events later
// that day (in the site's zone) not yet reminded, and records it. Anyone approved after
// ReminderHour that day just had the details, and isn't reminded.
func (a *App) remind(ctx context.Context) error {
	now := a.now()
	local := now.In(a.loc)
	y, m, d := local.Date()
	morning := time.Date(y, m, d, ReminderHour, 0, 0, 0, a.loc)
	if now.Before(morning) {
		return nil
	}
	tomorrow := time.Date(y, m, d+1, 0, 0, 0, 0, a.loc)
	list, err := a.repo.requests(ctx, `JOIN events_events e ON e.id = q.event_id
WHERE q.level = 'tag_along' AND q.status = 'approved' AND q.reminded_at IS NULL AND COALESCE(q.decided_at, 0) < ?
	AND e.status = 'scheduled' AND e.starts_at > ? AND e.starts_at < ?
ORDER BY e.starts_at, q.id`, morning.Unix(), now.Unix(), tomorrow.Unix())
	if err != nil {
		return err
	}
	var errs []error
	for _, q := range list {
		if err := a.remindOne(ctx, q); err != nil {
			errs = append(errs, fmt.Errorf("request %d: %w", q.ID, err))
		}
	}
	return errors.Join(errs...)
}

func (a *App) remindOne(ctx context.Context, q Request) error {
	e, err := a.repo.Get(ctx, q.EventID)
	if err != nil {
		return err
	}
	m, err := a.friendEmail(ctx, e.Public, q)
	if err != nil {
		return err
	}
	if m.ReplyTo, err = a.replyTo(ctx, e.Public, site.Host{}); err != nil {
		return err
	}
	m.Subject = "Today: " + e.Name()
	m.Paragraphs = []string{"Hi " + q.Name + ",", "See you later! You're tagging along to " + e.Name() + " today."}
	m.Facts = a.detailFacts(e)
	if err := a.send(ctx, m); err != nil {
		return err
	}
	_, err = a.repo.db.ExecContext(ctx, `UPDATE events_requests SET reminded_at = ? WHERE id = ?`, a.now().Unix(), q.ID)
	return err
}
