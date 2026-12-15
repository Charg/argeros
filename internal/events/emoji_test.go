package events

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestIsEmoji(t *testing.T) {
	for s, want := range map[string]bool{
		"🎳":             true,
		"🏖️":            true, // with a variation selector
		"👩‍🍳":           true, // a ZWJ sequence
		"👍🏽":            true, // with a skin tone
		"🧑🏽‍🤝‍🧑🏻":       true,
		"❤️":            true,
		"⭐":             true,
		"🇩🇰":            true,
		"🏴󠁧󠁢󠁳󠁣󠁴󠁿":       true,
		"":              false,
		":)":            false,
		"ab":            false,
		"a":             false,
		"🎳🎳":            false,
		"🎳 x":           false,
		" 🎳":            false,
		"🏽":             false, // a skin tone alone
		"\xe2\x80\x8d":  false,
		"🎳\xe2\x80\x8d": false,
		"🇩":             false,
		"🇩🇰🇸🇪":          false,
		"1️⃣":           false,
	} {
		if got := isEmoji(s); got != want {
			t.Errorf("isEmoji(%q) = %v, want %v", s, got, want)
		}
	}
}

// An event with an emoji is named with it on its pages, in its link preview, in its emails and
// in its invite.
func TestEmojiNamesTheEvent(t *testing.T) {
	ts := newTestSite(t)
	d := bowling(ts, ts.hosts.Grace)
	d.Emoji = "🎳"
	id := ts.create(d)
	path := "/events/" + strconv.FormatInt(id, 10)

	page := ts.get("", path).body
	for _, want := range []string{
		`<title>🎳 Bowling · argeros.net</title>`,
		`<meta property="og:title" content="🎳 Bowling">`,
		`<h1><span class="emoji" aria-hidden="true">🎳</span> Bowling</h1>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("no %s on the event page:\n%s", want, page)
		}
	}
	if list := ts.get("", "/events/").body; !strings.Contains(list, `"><span class="emoji" aria-hidden="true">🎳</span> Bowling</a></h3>`) {
		t.Errorf("the card has no emoji:\n%s", list)
	}
	if admin := ts.get("grace", "/events/admin").body; !strings.Contains(admin, `<span class="emoji" aria-hidden="true">🎳</span> Bowling</a>`) {
		t.Errorf("the admin page has no emoji:\n%s", admin)
	}

	ts.confirmRequest(id, "Sam Quill", "sam@quill.example", TagAlong, false)
	ts.decide("grace", ts.request(id, "sam@quill.example").ID, "approve")
	m := lastTo(t, ts, "sam@quill.example")
	if m.Subject != "You're tagging along to 🎳 Bowling" || !strings.Contains(m.Text, "tagging along to 🎳 Bowling!") {
		t.Errorf("approval %q:\n%s", m.Subject, m.Text)
	}
	if got := parseICS(t, m.Attachments[0].Data)["SUMMARY"]; got != "🎳 Bowling" {
		t.Errorf("SUMMARY %q", got)
	}

	fields := eventFields(ts)
	fields["emoji"] = []string{"🎳"}
	fields["venue_name"] = []string{"Lucky Strike"}
	fields["notify"] = []string{"1"}
	if res := ts.post("grace", "/events/admin/"+strconv.FormatInt(id, 10), fields, nil); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("edit: %s\n%s", res.Status, res.body)
	}
	if m := lastTo(t, ts, "sam@quill.example"); m.Subject != "Changed: 🎳 Bowling" {
		t.Errorf("change notice %q", m.Subject)
	}

	ts.clock = time.Date(2026, 12, 17, 8, 0, 0, 0, copenhagen)
	if err := ts.app.remind(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m := lastTo(t, ts, "sam@quill.example"); m.Subject != "Today: 🎳 Bowling" {
		t.Errorf("reminder %q", m.Subject)
	}

	ts.post("grace", "/events/admin/"+strconv.FormatInt(id, 10)+"/cancel", nil, nil)
	if m := lastTo(t, ts, "sam@quill.example"); m.Subject != "Cancelled: 🎳 Bowling" {
		t.Errorf("cancellation %q", m.Subject)
	}
}
