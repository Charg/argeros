package events

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"argeros.net/internal/hosts"
	"argeros.net/internal/store"
)

// testHosts are the hosts newTestStore makes, by name.
type testHosts struct{ Chris, Grace int64 }

// newTestStore is a store with the hosts' and the events' tables, and two hosts.
func newTestStore(t *testing.T) (*store.Store, testHosts) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, "hosts", (*hosts.Hosts)(nil).Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx, "events", New().Migrations()); err != nil {
		t.Fatal(err)
	}
	var h testHosts
	for _, p := range []struct {
		name string
		id   *int64
	}{{"Chris", &h.Chris}, {"Grace", &h.Grace}} {
		if err := st.QueryRowContext(ctx, `INSERT INTO hosts_hosts (name, email, webauthn_id, created_at)
VALUES (?, ?, ?, 0) RETURNING id`, p.name, strings.ToLower(p.name)+"@example.com", []byte(p.name)).Scan(p.id); err != nil {
			t.Fatal(err)
		}
	}
	return st, h
}

var testNow = time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)

func draft(title string, start time.Time, hostIDs ...int64) Draft {
	return Draft{Title: title, Start: start, VenueName: "The park", HostIDs: hostIDs}
}

func mustCreate(t *testing.T, r *Repo, d Draft) int64 {
	t.Helper()
	id, err := r.Create(context.Background(), d, testNow)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCreateAndGet(t *testing.T) {
	st, h := newTestStore(t)
	r := NewRepo(st)
	ctx := context.Background()
	d := Draft{
		Title:          "Bowling",
		Emoji:          " 🎳 ",
		Blurb:          "Grace's league night.",
		Start:          time.Date(2026, 12, 17, 19, 15, 0, 0, time.UTC),
		End:            time.Date(2026, 12, 17, 21, 0, 0, 0, time.UTC),
		VenueName:      "Mission Bowling Club",
		VenueAddress:   "3176 17th St",
		ImageAlt:       "Pins",
		Image:          "abc.jpg",
		MeetingDetails: "Lane 4, ask for Grace",
		Capacity:       6,
		HostIDs:        []int64{h.Grace, h.Chris},
	}
	id := mustCreate(t, r, d)
	got, err := r.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	want := Event{
		ID: id, Title: d.Title, Emoji: "🎳", Blurb: d.Blurb, Start: d.Start, End: d.End, VenueName: d.VenueName,
		VenueAddress: d.VenueAddress, Image: d.Image, ImageAlt: d.ImageAlt, Capacity: 6, Status: Scheduled,
		Hosts:          []Host{{h.Chris, "Chris"}, {h.Grace, "Grace"}},
		MeetingDetails: d.MeetingDetails,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	pub, err := r.GetPublic(ctx, id)
	if err != nil || !reflect.DeepEqual(pub, want.Public) {
		t.Errorf("public: %+v, %v", pub, err)
	}
	if _, err := r.Get(ctx, id+1); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing event: %v", err)
	}

	// Update replaces the details and the hosts.
	d.Title, d.Emoji, d.HostIDs, d.End, d.Capacity = "Bowling!", "👩‍🍳", []int64{h.Chris}, time.Time{}, 0
	if err := r.Update(ctx, id, d, testNow); err != nil {
		t.Fatal(err)
	}
	got, _ = r.Get(ctx, id)
	if got.Title != "Bowling!" || got.Emoji != "👩‍🍳" || !got.End.IsZero() || got.Capacity != 0 || !reflect.DeepEqual(got.Hosts, []Host{{h.Chris, "Chris"}}) {
		t.Errorf("updated: %+v", got)
	}
	if err := r.Update(ctx, id+1, d, testNow); !errors.Is(err, ErrNotFound) {
		t.Errorf("updating a missing event: %v", err)
	}
}

// Events from before migration 5 read as having no emoji.
func TestOldEventsHaveNoEmoji(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, "hosts", (*hosts.Hosts)(nil).Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx, "events", migrations[:4]); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := st.QueryRowContext(ctx, `INSERT INTO events_events (title, starts_at, created_at, updated_at)
VALUES ('Park', 0, 0, 0) RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx, "events", migrations); err != nil {
		t.Fatal(err)
	}
	e, err := NewRepo(st).GetPublic(ctx, id)
	if err != nil || e.Title != "Park" || e.Emoji != "" {
		t.Errorf("old event: %+v, %v", e, err)
	}
}

func TestDraftEmoji(t *testing.T) {
	for emoji, ok := range map[string]bool{
		"": true, " ": true, "🎳": true, "🏖️": true, "👩‍🍳": true, "👍🏽": true, " 🎉 ": true,
		":)": false, "ab": false, "🎳🎳": false, "🎳 x": false,
	} {
		d := Draft{Title: "x", Emoji: emoji, Start: testNow, HostIDs: []int64{1}}
		err := d.Validate()
		var invalid Invalid
		if ok && err != nil || !ok && (!errors.As(err, &invalid) || invalid["emoji"] == "") {
			t.Errorf("emoji %q: %v", emoji, err)
		}
	}
}

func TestRefusesAnEventWithoutHosts(t *testing.T) {
	st, h := newTestStore(t)
	r := NewRepo(st)
	ctx := context.Background()
	_, err := r.Create(ctx, draft("Lonely", testNow), testNow)
	var invalid Invalid
	if !errors.As(err, &invalid) || invalid["hosts"] == "" {
		t.Errorf("created an event with no host: %v", err)
	}
	id := mustCreate(t, r, draft("Park", testNow, h.Chris))
	if err := r.Update(ctx, id, draft("Park", testNow), testNow); err == nil {
		t.Error("updated an event to have no host")
	}
	if _, err := r.Create(ctx, draft("Ghost", testNow, 999), testNow); err == nil {
		t.Error("created an event hosted by no one we know")
	}
	var n int
	if err := st.QueryRow(`SELECT count(*) FROM events_events`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d events, %v; want 1", n, err)
	}
}

func TestDraftValidation(t *testing.T) {
	for name, d := range map[string]Draft{
		"title":    {Title: " ", Start: testNow, HostIDs: []int64{1}},
		"start":    {Title: "x", HostIDs: []int64{1}},
		"end":      {Title: "x", Start: testNow, End: testNow, HostIDs: []int64{1}},
		"capacity": {Title: "x", Start: testNow, Capacity: -1, HostIDs: []int64{1}},
	} {
		var invalid Invalid
		if err := d.Validate(); !errors.As(err, &invalid) || invalid[name] == "" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestUpcomingAndPast(t *testing.T) {
	st, h := newTestStore(t)
	r := NewRepo(st)
	ctx := context.Background()
	later := mustCreate(t, r, draft("Later", testNow.Add(48*time.Hour), h.Chris))
	soon := mustCreate(t, r, draft("Soon", testNow.Add(2*time.Hour), h.Grace))
	onNow := mustCreate(t, r, draft("On now", testNow.Add(-time.Hour), h.Grace))
	off := mustCreate(t, r, draft("Off", testNow.Add(time.Hour), h.Chris))
	if err := r.Cancel(ctx, off, testNow); err != nil {
		t.Fatal(err)
	}
	lastWeek := mustCreate(t, r, draft("Last week", testNow.Add(-7*24*time.Hour), h.Chris))
	yesterday := mustCreate(t, r, draft("Yesterday", testNow.Add(-24*time.Hour), h.Chris))
	offPast := mustCreate(t, r, draft("Off, past", testNow.Add(-48*time.Hour), h.Chris))
	if err := r.Cancel(ctx, offPast, testNow); err != nil {
		t.Fatal(err)
	}

	ids := func(list []Public, err error) []int64 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, e := range list {
			out = append(out, e.ID)
		}
		return out
	}
	if got, want := ids(r.Upcoming(ctx, testNow)), []int64{onNow, off, soon, later}; !reflect.DeepEqual(got, want) {
		t.Errorf("upcoming %v, want %v", got, want)
	}
	if got, want := ids(r.Past(ctx, testNow, 5)), []int64{yesterday, lastWeek}; !reflect.DeepEqual(got, want) {
		t.Errorf("past %v, want %v", got, want)
	}
	if got := ids(r.Past(ctx, testNow, 1)); len(got) != 1 {
		t.Errorf("past, limit 1: %v", got)
	}
	if got := ids(r.All(ctx)); len(got) != 7 {
		t.Errorf("all: %v", got)
	}
	cancelled, _ := r.GetPublic(ctx, off)
	if !cancelled.Cancelled() {
		t.Errorf("cancelled event: %+v", cancelled)
	}
	if err := r.Cancel(ctx, 999, testNow); !errors.Is(err, ErrNotFound) {
		t.Errorf("cancelling a missing event: %v", err)
	}
}

// Between is the events starting in a range, cancelled ones too, soonest first, as anyone may see
// them.
func TestBetween(t *testing.T) {
	st, h := newTestStore(t)
	r := NewRepo(st)
	ctx := context.Background()
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 1, 0)
	mustCreate(t, r, draft("Before", from.Add(-time.Second), h.Chris))
	first := mustCreate(t, r, draft("First", from, h.Chris))
	later := draft("Later", from.Add(20*24*time.Hour), h.Grace)
	later.MeetingDetails = "the green door"
	laterID := mustCreate(t, r, later)
	off := mustCreate(t, r, draft("Off", from.Add(10*24*time.Hour), h.Chris))
	if err := r.Cancel(ctx, off, testNow); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, r, draft("After", to, h.Chris))

	list, err := r.Between(ctx, from, to)
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, e := range list {
		got = append(got, e.ID)
	}
	if want := []int64{first, off, laterID}; !reflect.DeepEqual(got, want) {
		t.Errorf("between: %v, want %v", got, want)
	}
	if len(list) == 3 && (!list[1].Cancelled() || len(list[2].Hosts) != 1) {
		t.Errorf("between: %+v", list)
	}
}

// The public type has nothing a template could leak the meeting details through.
func TestPublicHasNoMeetingDetails(t *testing.T) {
	var check func(typ reflect.Type, path string)
	check = func(typ reflect.Type, path string) {
		switch typ.Kind() {
		case reflect.Struct:
			for f := range typ.Fields() {
				name := strings.ToLower(f.Name)
				if strings.Contains(name, "meeting") || strings.Contains(name, "private") || strings.Contains(name, "email") {
					t.Errorf("%s.%s is in the public type", path, f.Name)
				}
				check(f.Type, path+"."+f.Name)
			}
		case reflect.Slice, reflect.Pointer:
			check(typ.Elem(), path)
		}
	}
	check(reflect.TypeFor[Public](), "Public")
	if !strings.Contains(publicColumns, "title") || strings.Contains(publicColumns, "meeting") {
		t.Errorf("public columns: %s", publicColumns)
	}
}
