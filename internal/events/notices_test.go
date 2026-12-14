package events

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"argeros.net/internal/mail"
)

// parseICS is the properties of an iCalendar file's lines, unfolded and unescaped, by name
// (parameters dropped). It fails on a bare LF or a line over 75 octets.
func parseICS(t *testing.T, data []byte) map[string]string {
	t.Helper()
	s := string(data)
	for l := range strings.SplitSeq(s, "\r\n") {
		if len(l) > 75 {
			t.Errorf("line over 75 octets: %q", l)
		}
	}
	if strings.Contains(strings.ReplaceAll(s, "\r\n", ""), "\n") {
		t.Error("a bare LF")
	}
	s = strings.ReplaceAll(s, "\r\n ", "")
	props := map[string]string{}
	for l := range strings.SplitSeq(strings.TrimSuffix(s, "\r\n"), "\r\n") {
		name, value, ok := strings.Cut(l, ":")
		if !ok {
			t.Fatalf("not a property: %q", l)
		}
		name, _, _ = strings.Cut(name, ";")
		value = strings.NewReplacer(`\\`, `\`, `\;`, ";", `\,`, ",", `\n`, "\n", `\N`, "\n").Replace(value)
		if name == "BEGIN" || name == "END" {
			props[name+":"+value] = "yes"
			continue
		}
		props[name] = value
	}
	return props
}

func lastTo(t *testing.T, ts *testSite, addr string) mail.Message {
	t.Helper()
	msgs := ts.mail.to(addr)
	if len(msgs) == 0 {
		t.Fatalf("nothing sent to %s", addr)
	}
	return msgs[len(msgs)-1]
}

// friendMail checks what every email to a friend has: text, HTML, a manage link, and why.
func friendMail(t *testing.T, m mail.Message) {
	t.Helper()
	if m.Text == "" || !strings.Contains(m.HTML, "<p>") || !strings.Contains(m.Text, "You got this because") ||
		!strings.Contains(m.HTML, "You got this because") {
		t.Errorf("%q lacks text, HTML or why:\n%s", m.Subject, m.Text)
	}
	linkIn(t, m, "/events/r/")
}

const newSecret = "Back room, knock twice"

func bowling(ts *testSite, hosts ...int64) Draft {
	d := draft("Bowling", time.Date(2026, 12, 17, 18, 15, 0, 0, time.UTC), hosts...)
	d.End = time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)
	d.VenueName, d.VenueAddress = "Mission Bowling", "Vesterbrogade 1, 1620 København"
	d.MeetingDetails = secret + "\nAsk for lane 4; bring socks."
	return d
}

func TestApprovalEmail(t *testing.T) {
	ts := newTestSite(t)
	id := ts.create(bowling(ts, ts.hosts.Chris, ts.hosts.Grace))
	ts.confirmRequest(id, "Sam Quill", "sam@quill.example", TagAlong, false)
	if res := ts.decide("grace", ts.request(id, "sam@quill.example").ID, "approve"); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("approve: %s", res.Status)
	}
	m := lastTo(t, ts, "sam@quill.example")
	friendMail(t, m)
	if m.Subject != "You're tagging along to Bowling" || !strings.Contains(m.ReplyTo, "grace@example.com") {
		t.Errorf("approval %q, reply to %q", m.Subject, m.ReplyTo)
	}
	for _, want := range []string{secret, "Ask for lane 4", "Thu 17 Dec, 7:15–9pm", "Mission Bowling"} {
		if !strings.Contains(m.Text, want) || !strings.Contains(m.HTML, want) {
			t.Errorf("the approval lacks %q:\n%s", want, m.Text)
		}
	}
	if len(m.Attachments) != 1 || !strings.HasPrefix(m.Attachments[0].ContentType, "text/calendar") || !strings.HasSuffix(m.Attachments[0].Filename, ".ics") {
		t.Fatalf("attachments %+v", m.Attachments)
	}
	ics := parseICS(t, m.Attachments[0].Data)
	for k, want := range map[string]string{
		"BEGIN:VCALENDAR": "yes",
		"BEGIN:VEVENT":    "yes",
		"METHOD":          "PUBLISH",
		"UID":             "event-" + strconv.FormatInt(id, 10) + "@argeros.net",
		"DTSTART":         "20261217T181500Z",
		"DTEND":           "20261217T200000Z",
		"SUMMARY":         "Bowling",
		"LOCATION":        "Mission Bowling, Vesterbrogade 1, 1620 København",
		"DESCRIPTION":     secret + "\nAsk for lane 4; bring socks.",
		"URL":             origin + "/events/" + strconv.FormatInt(id, 10),
	} {
		if ics[k] != want {
			t.Errorf("ics %s = %q, want %q", k, ics[k], want)
		}
	}

	// A trusted friend's automatic approval brings the same email, replying to a host.
	if err := ts.repo.Trust(context.Background(), "pat@ruse.example", "Pat", ts.hosts.Grace, testNow); err != nil {
		t.Fatal(err)
	}
	ts.confirmRequest(id, "Pat Ruse", "pat@ruse.example", TagAlong, false)
	m = lastTo(t, ts, "pat@ruse.example")
	friendMail(t, m)
	if !strings.Contains(m.Text, secret) || len(m.Attachments) != 1 || m.ReplyTo == "" {
		t.Errorf("automatic approval email %q:\n%s", m.Subject, m.Text)
	}
	// The same UID: a calendar updates the event, not adds another.
	if parseICS(t, m.Attachments[0].Data)["UID"] != ics["UID"] {
		t.Error("the UID changed")
	}
}

func TestChangeNotices(t *testing.T) {
	ts := newTestSite(t)
	h := ts.hosts
	id := ts.create(bowling(ts, h.Chris, h.Grace))
	ts.confirmRequest(id, "Sam Quill", "sam@quill.example", TagAlong, false)
	ts.decide("grace", ts.request(id, "sam@quill.example").ID, "approve")
	ts.confirmRequest(id, "Uma Vale", "uma@vale.example", Interested, false)
	ts.confirmRequest(id, "Pat Ruse", "pat@ruse.example", TagAlong, false)
	edit := "/events/admin/" + strconv.FormatInt(id, 10)
	if body := ts.get("chris", edit).body; !strings.Contains(body, "Notify 2 people?") || !strings.Contains(body, `name="notify" value="1" checked`) {
		t.Errorf("the editor doesn't offer to notify:\n%s", body)
	}
	fields := func(venue, details string, notify bool) map[string][]string {
		f := eventFields(ts)
		f["start"], f["end"] = []string{"2026-12-17T19:15"}, []string{"2026-12-17T21:00"}
		f["venue_name"], f["venue_address"], f["meeting_details"] = []string{venue}, []string{"Vesterbrogade 1, 1620 København"}, []string{details}
		f["capacity"] = []string{""}
		if notify {
			f["notify"] = []string{"1"}
		}
		return f
	}
	counts := func() map[string]int {
		return map[string]int{
			"sam": len(ts.mail.to("sam@quill.example")), "uma": len(ts.mail.to("uma@vale.example")),
			"pat": len(ts.mail.to("pat@ruse.example")),
		}
	}

	// Unticked: no one is told.
	before := counts()
	if res := ts.post("chris", edit, fields("Mission Bowling", newSecret, false), nil); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("edit: %s\n%s", res.Status, res.body)
	}
	if after := counts(); after["sam"] != before["sam"] || after["uma"] != before["uma"] {
		t.Error("told of a change without being asked to")
	}

	// A new venue: tag-alongs get the details, interested people the venue only.
	if res := ts.post("chris", edit, fields("Lucky Strike", newSecret, true), nil); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("edit: %s", res.Status)
	}
	after := counts()
	if after["sam"] != before["sam"]+1 || after["uma"] != before["uma"]+1 || after["pat"] != before["pat"] {
		t.Fatalf("emails before %v, after %v", before, after)
	}
	sam := lastTo(t, ts, "sam@quill.example")
	friendMail(t, sam)
	if !strings.Contains(sam.Subject, "Changed: Bowling") || !strings.Contains(sam.Text, "Lucky Strike") || !strings.Contains(sam.Text, newSecret) || len(sam.Attachments) != 1 {
		t.Errorf("tag-along's change notice %q:\n%s", sam.Subject, sam.Text)
	}
	uma := lastTo(t, ts, "uma@vale.example")
	friendMail(t, uma)
	if !strings.Contains(uma.Text, "Lucky Strike") || len(uma.Attachments) != 0 {
		t.Errorf("interested change notice:\n%s", uma.Text)
	}
	for _, s := range []string{newSecret, secret, "meeting details"} {
		if strings.Contains(uma.Text, s) || strings.Contains(uma.HTML, s) {
			t.Errorf("an interested person's notice holds %q", s)
		}
	}

	// Only the meeting details: interested people hear nothing.
	before = counts()
	ts.post("chris", edit, fields("Lucky Strike", "Upstairs", true), nil)
	after = counts()
	if after["sam"] != before["sam"]+1 || after["uma"] != before["uma"] {
		t.Errorf("meeting details changed: emails before %v, after %v", before, after)
	}
	if !strings.Contains(lastTo(t, ts, "sam@quill.example").Text, "Upstairs") {
		t.Error("the tag-along wasn't sent the new details")
	}
}

func TestCancelNotices(t *testing.T) {
	ts := newTestSite(t)
	id := ts.create(bowling(ts, ts.hosts.Grace))
	ts.confirmRequest(id, "Sam Quill", "sam@quill.example", TagAlong, false)
	ts.decide("grace", ts.request(id, "sam@quill.example").ID, "approve")
	ts.confirmRequest(id, "Uma Vale", "uma@vale.example", Interested, false)
	ts.confirmRequest(id, "Pat Ruse", "pat@ruse.example", TagAlong, false)
	kit := ts.confirmRequest(id, "Kit Ode", "kit@ode.example", Interested, false)
	ts.form("", kit, url.Values{"action": {"withdraw"}}, "")
	ts.ask(id, asking("Lee Unconfirmed", "lee@x.example", Interested, false), "")
	cancel := "/events/admin/" + strconv.FormatInt(id, 10) + "/cancel"
	if body := ts.get("grace", cancel).body; !strings.Contains(body, "email the 2 people coming") {
		t.Errorf("the cancel page doesn't say who's told:\n%s", body)
	}
	before := map[string]int{}
	for _, a := range []string{"sam@quill.example", "uma@vale.example", "pat@ruse.example", "kit@ode.example", "lee@x.example"} {
		before[a] = len(ts.mail.to(a))
	}
	if res := ts.post("grace", cancel, nil, nil); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("cancel: %s", res.Status)
	}
	for a, n := range before {
		told := len(ts.mail.to(a)) - n
		want := 0
		if a == "sam@quill.example" || a == "uma@vale.example" {
			want = 1
		}
		if told != want {
			t.Errorf("%s got %d cancellations, want %d", a, told, want)
		}
	}
	m := lastTo(t, ts, "uma@vale.example")
	friendMail(t, m)
	if m.Subject != "Cancelled: Bowling" || strings.Contains(m.Text, secret) {
		t.Errorf("cancellation %q:\n%s", m.Subject, m.Text)
	}
	if ics := lastTo(t, ts, "sam@quill.example").Attachments; len(ics) != 1 || parseICS(t, ics[0].Data)["STATUS"] != "CANCELLED" {
		t.Error("the tag-along's cancellation has no cancelled invite")
	}
}

func TestMorningReminder(t *testing.T) {
	ts := newTestSite(t)
	ctx := context.Background()
	today := ts.create(bowling(ts, ts.hosts.Grace)) // Thu 17 Dec, 7:15pm in Copenhagen
	tomorrow := ts.create(draft("Skating", time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC), ts.hosts.Grace))
	for _, id := range []int64{today, tomorrow} {
		ts.confirmRequest(id, "Sam Quill", "sam@quill.example", TagAlong, false)
		ts.decide("grace", ts.request(id, "sam@quill.example").ID, "approve")
	}
	ts.confirmRequest(today, "Pat Ruse", "pat@ruse.example", TagAlong, false)   // pending
	ts.confirmRequest(today, "Uma Vale", "uma@vale.example", Interested, false) // interested
	reminders := func() int {
		n := 0
		for _, a := range []string{"sam@quill.example", "pat@ruse.example", "uma@vale.example"} {
			for _, m := range ts.mail.to(a) {
				if strings.HasPrefix(m.Subject, "Today: ") {
					n++
				}
			}
		}
		return n
	}
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, copenhagen) }
	run := func(app *App, now time.Time) {
		t.Helper()
		ts.clock = now
		app.now = func() time.Time { return now }
		if err := app.remind(ctx); err != nil {
			t.Fatal(err)
		}
	}

	run(ts.app, at(16, 8, 0)) // the day before
	run(ts.app, at(17, 7, 59))
	if n := reminders(); n != 0 {
		t.Fatalf("%d reminders before 8am on the day", n)
	}
	run(ts.app, at(17, 8, 0))
	if n := reminders(); n != 1 {
		t.Fatalf("%d reminders at 8am, want 1", n)
	}
	m := lastTo(t, ts, "sam@quill.example")
	friendMail(t, m)
	if m.Subject != "Today: Bowling" || !strings.Contains(m.Text, secret) {
		t.Errorf("reminder %q:\n%s", m.Subject, m.Text)
	}
	run(ts.app, at(17, 8, 1))
	run(ts.app, at(17, 12, 0))
	// After a restart: a new app on the same store.
	restarted := New()
	restarted.Register(http.NewServeMux(), ts.app.deps)
	run(restarted, at(17, 9, 0))
	if n := reminders(); n != 1 {
		t.Errorf("%d reminders after more ticks and a restart, want 1", n)
	}
	run(restarted, at(18, 8, 0))
	if n := reminders(); n != 2 || lastTo(t, ts, "sam@quill.example").Subject != "Today: Skating" {
		t.Errorf("%d reminders the next day, want 2", n)
	}
}
