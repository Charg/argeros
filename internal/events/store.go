package events

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"argeros.net/internal/store"
)

// migrations is the events app's schema history. Times are Unix seconds (UTC). An event's
// meeting details are private: only Repo.Get selects that column.
var migrations = []string{
	`CREATE TABLE events_events (
	id              INTEGER PRIMARY KEY,
	title           TEXT    NOT NULL,
	blurb           TEXT    NOT NULL DEFAULT '',
	starts_at       INTEGER NOT NULL,
	ends_at         INTEGER,
	venue_name      TEXT    NOT NULL DEFAULT '',
	venue_address   TEXT    NOT NULL DEFAULT '',
	image           TEXT    NOT NULL DEFAULT '',
	image_alt       TEXT    NOT NULL DEFAULT '',
	meeting_details TEXT    NOT NULL DEFAULT '',
	capacity        INTEGER,
	status          TEXT    NOT NULL DEFAULT 'scheduled' CHECK (status IN ('scheduled', 'cancelled')),
	created_at      INTEGER NOT NULL,
	updated_at      INTEGER NOT NULL
);
CREATE INDEX events_events_starts_at ON events_events (starts_at);
CREATE TABLE events_hosts (
	event_id INTEGER NOT NULL REFERENCES events_events (id) ON DELETE CASCADE,
	host_id  INTEGER NOT NULL REFERENCES hosts_hosts (id),
	PRIMARY KEY (event_id, host_id)
);
CREATE INDEX events_hosts_host ON events_hosts (host_id)`,
	// 2: friends' requests to come. A request's secrets (its confirmation token, its manage tokens)
	// are stored as their SHA-256; an attempt's key is the SHA-256 of what it limits ("ip:...").
	`CREATE TABLE events_requests (
	id                 INTEGER PRIMARY KEY,
	event_id           INTEGER NOT NULL REFERENCES events_events (id) ON DELETE CASCADE,
	name               TEXT    NOT NULL,
	email              TEXT    NOT NULL,
	level              TEXT    NOT NULL CHECK (level IN ('tag_along', 'interested')),
	public             INTEGER NOT NULL DEFAULT 0,
	status             TEXT    NOT NULL DEFAULT 'unconfirmed'
		CHECK (status IN ('unconfirmed', 'pending', 'approved', 'declined', 'withdrawn')),
	confirm_hash       BLOB    UNIQUE,
	confirm_expires_at INTEGER,
	created_at         INTEGER NOT NULL,
	updated_at         INTEGER NOT NULL,
	confirmed_at       INTEGER,
	UNIQUE (event_id, email)
);
CREATE INDEX events_requests_status ON events_requests (status, event_id);
CREATE TABLE events_manage_tokens (
	hash       BLOB    PRIMARY KEY,
	request_id INTEGER NOT NULL REFERENCES events_requests (id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL
);
CREATE INDEX events_manage_tokens_request ON events_manage_tokens (request_id);
CREATE TABLE events_attempts (
	key BLOB    NOT NULL,
	at  INTEGER NOT NULL
);
CREATE INDEX events_attempts_key ON events_attempts (key, at)`,
	// 3: hosts' decisions on requests (decided_by is NULL for a trusted friend's automatic
	// approval), and the trusted friends, whose tag-alongs need no host.
	`ALTER TABLE events_requests ADD COLUMN decided_by INTEGER REFERENCES hosts_hosts (id);
ALTER TABLE events_requests ADD COLUMN decided_at INTEGER;
CREATE TABLE events_trusted (
	email    TEXT    PRIMARY KEY,
	name     TEXT    NOT NULL,
	added_by INTEGER REFERENCES hosts_hosts (id),
	added_at INTEGER NOT NULL
)`,
	// 4: when an approved tag-along was sent the morning-of reminder.
	`ALTER TABLE events_requests ADD COLUMN reminded_at INTEGER`,
	// 5: an event's emoji, shown with its title; '' for none.
	`ALTER TABLE events_events ADD COLUMN emoji TEXT NOT NULL DEFAULT ''`,
}

// Status is whether an event is still on.
type Status string

const (
	Scheduled Status = "scheduled"
	Cancelled Status = "cancelled"
)

// UpcomingGrace is how long after its start an event still counts as upcoming: it may be on now.
const UpcomingGrace = 3 * time.Hour

// Host is one of an event's hosts, as the public sees them.
type Host struct {
	ID   int64
	Name string
}

// Public is an event as anyone may see it. It has no meeting details, so a public page can't
// show them.
type Public struct {
	ID    int64
	Title string
	// Emoji is one emoji shown with the title, or "".
	Emoji string
	Blurb string
	Start time.Time
	// End is zero when the event has no set end.
	End          time.Time
	VenueName    string
	VenueAddress string
	// Image is the file name of the event's image under /events/images/, or "".
	Image    string
	ImageAlt string
	// Capacity is how many people may come, 0 for no limit.
	Capacity int
	Status   Status
	Hosts    []Host
}

// Name is the event as it is named to people: its emoji and title ("🎳 Bowling"), or its title
// alone. Pages, link previews and emails name an event with Name (templates with the "name"
// partial, templates/_name.html), never by putting the emoji and title together themselves.
func (e Public) Name() string {
	if e.Emoji == "" {
		return e.Title
	}
	return e.Emoji + " " + e.Title
}

// Cancelled reports whether the event is off.
func (e Public) Cancelled() bool { return e.Status == Cancelled }

// Open reports whether friends may still ask to come at now: the event is on and hasn't passed.
func (e Public) Open(now time.Time) bool {
	return !e.Cancelled() && now.Before(e.Start.Add(UpcomingGrace))
}

// Event is an event with its private meeting details, for the hosts.
type Event struct {
	Public
	// MeetingDetails are only for the hosts and the people they approve.
	MeetingDetails string
}

// Draft is what a host writes to create or change an event.
type Draft struct {
	Title          string
	Emoji          string
	Blurb          string
	Start, End     time.Time
	VenueName      string
	VenueAddress   string
	Image          string
	ImageAlt       string
	MeetingDetails string
	Capacity       int
	HostIDs        []int64
}

// Invalid is a draft's problems, by field, in words for the host.
type Invalid map[string]string

func (v Invalid) Error() string {
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+": "+v[k])
	}
	return "events: invalid event: " + strings.Join(parts, "; ")
}

// Validate is the draft's problems, or nil.
func (d *Draft) Validate() error {
	v := Invalid{}
	d.Title = strings.TrimSpace(d.Title)
	if d.Title == "" {
		v["title"] = "Give it a title."
	}
	d.Emoji = strings.TrimSpace(d.Emoji)
	if d.Emoji != "" && !isEmoji(d.Emoji) {
		v["emoji"] = "Just one emoji, or none."
	}
	if d.Start.IsZero() {
		v["start"] = "When does it start?"
	}
	if !d.End.IsZero() && !d.End.After(d.Start) {
		v["end"] = "It has to end after it starts."
	}
	if d.Capacity < 0 {
		v["capacity"] = "Leave it empty for no limit."
	}
	if len(d.HostIDs) == 0 {
		v["hosts"] = "Someone has to host it."
	}
	if len(v) > 0 {
		return v
	}
	return nil
}

// ErrNotFound is an event that doesn't exist.
var ErrNotFound = errors.New("events: no such event")

// Repo is the events in the store.
type Repo struct {
	db *store.Store
}

// NewRepo is the events in db, which must have the events app's migrations applied.
func NewRepo(db *store.Store) *Repo { return &Repo{db: db} }

func nullTime(t time.Time) sql.NullInt64 {
	if t.IsZero() {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: t.Unix(), Valid: true}
}

func nullInt(n int) sql.NullInt64 {
	if n == 0 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(n), Valid: true}
}

// Create adds an event from d and returns its ID.
func (r *Repo) Create(ctx context.Context, d Draft, now time.Time) (int64, error) {
	if err := d.Validate(); err != nil {
		return 0, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO events_events
	(title, emoji, blurb, starts_at, ends_at, venue_name, venue_address, image, image_alt, meeting_details, capacity, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		d.Title, d.Emoji, d.Blurb, d.Start.Unix(), nullTime(d.End), d.VenueName, d.VenueAddress, d.Image, d.ImageAlt,
		d.MeetingDetails, nullInt(d.Capacity), now.Unix(), now.Unix()).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("events: create: %w", err)
	}
	if err := setHosts(ctx, tx, id, d.HostIDs); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// Update replaces event id's details with d. It doesn't change whether it is cancelled.
func (r *Repo) Update(ctx context.Context, id int64, d Draft, now time.Time) error {
	if err := d.Validate(); err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE events_events SET title = ?, emoji = ?, blurb = ?, starts_at = ?, ends_at = ?,
	venue_name = ?, venue_address = ?, image = ?, image_alt = ?, meeting_details = ?, capacity = ?, updated_at = ?
WHERE id = ?`,
		d.Title, d.Emoji, d.Blurb, d.Start.Unix(), nullTime(d.End), d.VenueName, d.VenueAddress, d.Image, d.ImageAlt,
		d.MeetingDetails, nullInt(d.Capacity), now.Unix(), id)
	if err != nil {
		return fmt.Errorf("events: update %d: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM events_hosts WHERE event_id = ?`, id); err != nil {
		return err
	}
	if err := setHosts(ctx, tx, id, d.HostIDs); err != nil {
		return err
	}
	return tx.Commit()
}

func setHosts(ctx context.Context, tx *sql.Tx, id int64, hostIDs []int64) error {
	for _, h := range hostIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO events_hosts (event_id, host_id) VALUES (?, ?)`, id, h); err != nil {
			return fmt.Errorf("events: host %d of event %d: %w", h, id, err)
		}
	}
	return nil
}

// Cancel calls event id off. It stays, for the record.
func (r *Repo) Cancel(ctx context.Context, id int64, now time.Time) error {
	res, err := r.db.ExecContext(ctx, `UPDATE events_events SET status = ?, updated_at = ? WHERE id = ?`, Cancelled, now.Unix(), id)
	if err != nil {
		return fmt.Errorf("events: cancel %d: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// publicColumns are the columns of Public, in scanPublic's order. Never add meeting_details.
const publicColumns = `id, title, blurb, starts_at, ends_at, venue_name, venue_address, image, image_alt, capacity, status, emoji`

type scanner interface{ Scan(dest ...any) error }

func scanPublic(row scanner, extra ...any) (Public, error) {
	var e Public
	var start int64
	var end, capacity sql.NullInt64
	dest := append([]any{&e.ID, &e.Title, &e.Blurb, &start, &end, &e.VenueName, &e.VenueAddress, &e.Image, &e.ImageAlt,
		&capacity, &e.Status, &e.Emoji}, extra...)
	if err := row.Scan(dest...); err != nil {
		return Public{}, err
	}
	e.Start = time.Unix(start, 0).UTC()
	if end.Valid {
		e.End = time.Unix(end.Int64, 0).UTC()
	}
	e.Capacity = int(capacity.Int64)
	return e, nil
}

// Get is event id with its meeting details, for the hosts.
func (r *Repo) Get(ctx context.Context, id int64) (Event, error) {
	var e Event
	p, err := scanPublic(r.db.QueryRowContext(ctx,
		`SELECT `+publicColumns+`, meeting_details FROM events_events WHERE id = ?`, id), &e.MeetingDetails)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if err != nil {
		return Event{}, fmt.Errorf("events: get %d: %w", id, err)
	}
	e.Public = p
	if err := r.addHosts(ctx, []*Public{&e.Public}); err != nil {
		return Event{}, err
	}
	return e, nil
}

// GetPublic is event id as anyone may see it.
func (r *Repo) GetPublic(ctx context.Context, id int64) (Public, error) {
	e, err := scanPublic(r.db.QueryRowContext(ctx, `SELECT `+publicColumns+` FROM events_events WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Public{}, ErrNotFound
	}
	if err != nil {
		return Public{}, fmt.Errorf("events: get %d: %w", id, err)
	}
	if err := r.addHosts(ctx, []*Public{&e}); err != nil {
		return Public{}, err
	}
	return e, nil
}

// Upcoming is the events still to come (or started less than UpcomingGrace before now),
// cancelled ones too, soonest first: a cancelled event stays on the events page, marked as
// cancelled.
func (r *Repo) Upcoming(ctx context.Context, now time.Time) ([]Public, error) {
	return r.list(ctx, `WHERE starts_at >= ? ORDER BY starts_at, id`, now.Add(-UpcomingGrace).Unix())
}

// Past is the last limit events that have been, not cancelled, latest first.
func (r *Repo) Past(ctx context.Context, now time.Time, limit int) ([]Public, error) {
	return r.list(ctx, `WHERE status = 'scheduled' AND starts_at < ? ORDER BY starts_at DESC, id DESC LIMIT ?`,
		now.Add(-UpcomingGrace).Unix(), limit)
}

// Between is the events starting at or after from and before to, cancelled ones too, soonest
// first.
func (r *Repo) Between(ctx context.Context, from, to time.Time) ([]Public, error) {
	return r.list(ctx, `WHERE starts_at >= ? AND starts_at < ? ORDER BY starts_at, id`, from.Unix(), to.Unix())
}

// All is every event, cancelled ones too, latest first, for the hosts.
func (r *Repo) All(ctx context.Context) ([]Public, error) {
	return r.list(ctx, `ORDER BY starts_at DESC, id DESC`)
}

func (r *Repo) list(ctx context.Context, where string, args ...any) ([]Public, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+publicColumns+` FROM events_events `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("events: list: %w", err)
	}
	var list []Public
	for rows.Next() {
		e, err := scanPublic(rows)
		if err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("events: list: %w", err)
		}
		list = append(list, e)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("events: list: %w", err)
	}
	ptrs := make([]*Public, len(list))
	for i := range list {
		ptrs[i] = &list[i]
	}
	return list, r.addHosts(ctx, ptrs)
}

// addHosts fills in the hosts of events. Hosts' names come from the hosts app's table, which
// events_hosts references.
func (r *Repo) addHosts(ctx context.Context, events []*Public) error {
	if len(events) == 0 {
		return nil
	}
	byID := map[int64]*Public{}
	ids := make([]any, 0, len(events))
	for _, e := range events {
		byID[e.ID] = e
		ids = append(ids, e.ID)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT eh.event_id, h.id, h.name FROM events_hosts eh
JOIN hosts_hosts h ON h.id = eh.host_id
WHERE eh.event_id IN (?`+strings.Repeat(", ?", len(ids)-1)+`) ORDER BY h.id`, ids...)
	if err != nil {
		return fmt.Errorf("events: hosts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var h Host
		if err := rows.Scan(&id, &h.ID, &h.Name); err != nil {
			return fmt.Errorf("events: hosts: %w", err)
		}
		byID[id].Hosts = append(byID[id].Hosts, h)
	}
	return rows.Err()
}

// ImageInUse reports whether any event shows the image name.
func (r *Repo) ImageInUse(ctx context.Context, name string) (bool, error) {
	var n int
	err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM events_events WHERE image = ?`, name).Scan(&n)
	return n > 0, err
}

// Hosts is every host, to choose an event's hosts from.
func (r *Repo) Hosts(ctx context.Context) ([]Host, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, name FROM hosts_hosts ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("events: hosts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var hosts []Host
	for rows.Next() {
		var h Host
		if err := rows.Scan(&h.ID, &h.Name); err != nil {
			return nil, err
		}
		hosts = append(hosts, h)
	}
	return hosts, rows.Err()
}
