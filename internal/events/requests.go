package events

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Level is how much a friend wants to come.
type Level string

const (
	// TagAlong asks to come: a host approves it, and only then are the meeting details sent.
	TagAlong Level = "tag_along"
	// Interested needs no approval and gets no meeting details: only news of changes.
	Interested Level = "interested"
)

// RequestStatus is where a request is.
type RequestStatus string

const (
	// Unconfirmed is waiting for the friend to click the link emailed to them.
	Unconfirmed RequestStatus = "unconfirmed"
	// Pending is a confirmed tag-along waiting for a host.
	Pending RequestStatus = "pending"
	// Approved is a tag-along a host approved, or a confirmed interested request.
	Approved RequestStatus = "approved"
	// Declined is a tag-along a host declined. The friend is never told: to them it is pending.
	Declined RequestStatus = "declined"
	// Withdrawn is a request its friend took back.
	Withdrawn RequestStatus = "withdrawn"
)

// ConfirmLifetime is how long a confirmation link works.
const ConfirmLifetime = 48 * time.Hour

// Request is a friend's ask to come to an event. It holds their name and email: only the hosts'
// pages and the friend's own manage page show it. Public pages get a Turnout.
type Request struct {
	ID      int64
	EventID int64
	Name    string
	// Email is lower case.
	Email  string
	Level  Level
	Public bool
	Status RequestStatus
	// CreatedAt and UpdatedAt are in UTC.
	CreatedAt, UpdatedAt time.Time
	// DecidedBy is the host who last approved or declined it, 0 for none (or a trusted friend's
	// automatic approval); DecidedAt is when, zero for never.
	DecidedBy int64
	DecidedAt time.Time
}

// Live reports whether the request is confirmed and not withdrawn.
func (q Request) Live() bool {
	return q.Status == Pending || q.Status == Approved || q.Status == Declined
}

// Coming reports whether the request counts: an approved tag-along or a confirmed interested one.
func (q Request) Coming() bool { return q.Status == Approved }

var (
	// ErrBadLink is a confirmation or manage token that matches no request.
	ErrBadLink = errors.New("events: no request has that link")
	// ErrExpired is a confirmation link past ConfirmLifetime.
	ErrExpired = errors.New("events: the link has expired")
	// ErrClosed is a request on an event that is cancelled or has passed.
	ErrClosed = errors.New("events: the event is cancelled or has passed")
	// ErrBadAction is a change a request can't take.
	ErrBadAction = errors.New("events: no such change")
)

// newToken is a random 32-byte token for a link, and the hash the store keeps of it.
func newToken() (token string, hash []byte) {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, tokenHash(token)
}

func tokenHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// querier is the store or a transaction in it.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const requestColumns = `id, event_id, name, email, level, public, status, created_at, updated_at, decided_by, decided_at`

func scanRequest(row scanner, extra ...any) (Request, error) {
	var q Request
	var created, updated int64
	var decidedBy, decidedAt sql.NullInt64
	dest := append([]any{&q.ID, &q.EventID, &q.Name, &q.Email, &q.Level, &q.Public, &q.Status, &created, &updated,
		&decidedBy, &decidedAt}, extra...)
	if err := row.Scan(dest...); err != nil {
		return Request{}, err
	}
	q.CreatedAt = time.Unix(created, 0).UTC()
	q.UpdatedAt = time.Unix(updated, 0).UTC()
	q.DecidedBy = decidedBy.Int64
	if decidedAt.Valid {
		q.DecidedAt = time.Unix(decidedAt.Int64, 0).UTC()
	}
	return q, nil
}

func getRequest(ctx context.Context, db querier, id int64) (Request, error) {
	q, err := scanRequest(db.QueryRowContext(ctx, `SELECT `+requestColumns+` FROM events_requests WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Request{}, ErrBadLink
	}
	return q, err
}

// eventOpen is ErrClosed unless event id is open at now.
func eventOpen(ctx context.Context, db querier, id int64, now time.Time) error {
	var status Status
	var start int64
	err := db.QueryRowContext(ctx, `SELECT status, starts_at FROM events_events WHERE id = ?`, id).Scan(&status, &start)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !(Public{Status: status, Start: time.Unix(start, 0)}).Open(now) {
		return ErrClosed
	}
	return nil
}

// mintManage gives request id another manage token: every email to its friend carries a fresh one,
// and they all keep working.
func mintManage(ctx context.Context, db querier, id int64, now time.Time) (string, error) {
	token, hash := newToken()
	if _, err := db.ExecContext(ctx, `INSERT INTO events_manage_tokens (hash, request_id, created_at) VALUES (?, ?, ?)`,
		hash, id, now.Unix()); err != nil {
		return "", fmt.Errorf("events: manage token for request %d: %w", id, err)
	}
	return token, nil
}

// ManageToken is a new manage link's token for request id.
func (r *Repo) ManageToken(ctx context.Context, id int64, now time.Time) (string, error) {
	return mintManage(ctx, r.db, id, now)
}

// Ask records a friend's ask to come to event eventID. A second ask from the same email updates
// the first while it is unconfirmed or withdrawn, and needs confirming again: confirm is the token
// for its confirmation link. An ask on a confirmed request changes nothing (only its friend may,
// from the manage page): manage is the token of a manage link to send them instead.
func (r *Repo) Ask(ctx context.Context, eventID int64, name, email string, level Level, public bool, now time.Time) (q Request, confirm, manage string, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Request{}, "", "", err
	}
	defer func() { _ = tx.Rollback() }()
	if err := eventOpen(ctx, tx, eventID, now); err != nil {
		return Request{}, "", "", err
	}
	email = strings.ToLower(email)
	q, err = scanRequest(tx.QueryRowContext(ctx, `SELECT `+requestColumns+` FROM events_requests WHERE event_id = ? AND email = ?`,
		eventID, email))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		q, err = scanRequest(tx.QueryRowContext(ctx, `INSERT INTO events_requests
	(event_id, name, email, level, public, status, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, 'unconfirmed', ?, ?) RETURNING `+requestColumns,
			eventID, name, email, level, public, now.Unix(), now.Unix()))
	case err != nil:
	case q.Live():
		if manage, err = mintManage(ctx, tx, q.ID, now); err != nil {
			return Request{}, "", "", err
		}
		return q, "", manage, tx.Commit()
	default:
		q, err = scanRequest(tx.QueryRowContext(ctx, `UPDATE events_requests
SET name = ?, level = ?, public = ?, status = 'unconfirmed', updated_at = ? WHERE id = ? RETURNING `+requestColumns,
			name, level, public, now.Unix(), q.ID))
	}
	if err != nil {
		return Request{}, "", "", fmt.Errorf("events: ask: %w", err)
	}
	confirm, hash := newToken()
	if _, err := tx.ExecContext(ctx, `UPDATE events_requests SET confirm_hash = ?, confirm_expires_at = ? WHERE id = ?`,
		hash, now.Add(ConfirmLifetime).Unix(), q.ID); err != nil {
		return Request{}, "", "", fmt.Errorf("events: ask: %w", err)
	}
	return q, confirm, "", tx.Commit()
}

// Confirmation is the request a confirmation token is for, while it works.
func (r *Repo) Confirmation(ctx context.Context, token string, now time.Time) (Request, error) {
	return confirmation(ctx, r.db, token, now)
}

func confirmation(ctx context.Context, db querier, token string, now time.Time) (Request, error) {
	var expires int64
	q, err := scanRequest(db.QueryRowContext(ctx, `SELECT `+requestColumns+`, confirm_expires_at
FROM events_requests WHERE confirm_hash = ?`, tokenHash(token)), &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return Request{}, ErrBadLink
	}
	if err != nil {
		return Request{}, fmt.Errorf("events: confirmation: %w", err)
	}
	if now.Unix() >= expires {
		return Request{}, ErrExpired
	}
	return q, nil
}

// Change is what a change to a request did, for the notices it calls for.
type Change struct {
	Before, After Request
	// Manage is a new manage token for the request.
	Manage string
}

// Confirm confirms the request a confirmation token is for: it works once. A tag-along then waits
// for a host; an interested request counts at once.
func (r *Repo) Confirm(ctx context.Context, token string, now time.Time) (Change, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Change{}, err
	}
	defer func() { _ = tx.Rollback() }()
	q, err := confirmation(ctx, tx, token, now)
	if err != nil {
		return Change{}, err
	}
	if err := eventOpen(ctx, tx, q.EventID, now); err != nil {
		return Change{}, err
	}
	c := Change{Before: q, After: q}
	if !q.Live() {
		if c.After.Status, err = r.settle(ctx, tx, q, now); err != nil {
			return Change{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE events_requests
SET confirm_hash = NULL, confirm_expires_at = NULL, confirmed_at = ? WHERE id = ?`, now.Unix(), q.ID); err != nil {
		return Change{}, fmt.Errorf("events: confirm %d: %w", q.ID, err)
	}
	if c.After, err = save(ctx, tx, c.Before, c.After, 0, now); err != nil {
		return Change{}, err
	}
	if c.Manage, err = mintManage(ctx, tx, q.ID, now); err != nil {
		return Change{}, err
	}
	return c, tx.Commit()
}

// settle is the status q gets once its friend has confirmed it (or changed its level): an
// interested request counts; a tag-along waits for a host, unless its email is trusted and the
// event has room.
func (r *Repo) settle(ctx context.Context, tx *sql.Tx, q Request, _ time.Time) (RequestStatus, error) {
	if q.Level == Interested {
		return Approved, nil
	}
	var trusted bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM events_trusted WHERE email = ?)`, q.Email).Scan(&trusted); err != nil {
		return "", fmt.Errorf("events: trusted %d: %w", q.ID, err)
	}
	if !trusted {
		return Pending, nil
	}
	room, err := hasRoom(ctx, tx, q)
	if err != nil || !room {
		return Pending, err
	}
	return Approved, nil
}

// hasRoom reports whether q's event has a place for one more approved tag-along, besides q.
func hasRoom(ctx context.Context, db querier, q Request) (bool, error) {
	var capacity sql.NullInt64
	var taken int
	err := db.QueryRowContext(ctx, `SELECT e.capacity, (SELECT count(*) FROM events_requests
	WHERE event_id = e.id AND id != ? AND level = 'tag_along' AND status = 'approved')
FROM events_events e WHERE e.id = ?`, q.ID, q.EventID).Scan(&capacity, &taken)
	if err != nil {
		return false, fmt.Errorf("events: room at %d: %w", q.EventID, err)
	}
	return !capacity.Valid || int64(taken) < capacity.Int64, nil
}

// save writes after's level, visibility and status over before's. A new status records who
// decided it: by (a host's ID) or 0, at now when it approves or declines a tag-along.
func save(ctx context.Context, tx *sql.Tx, before, after Request, by int64, now time.Time) (Request, error) {
	if after.Status != before.Status {
		after.DecidedBy, after.DecidedAt = 0, time.Time{}
		if after.Level == TagAlong && (after.Status == Approved || after.Status == Declined) {
			after.DecidedBy, after.DecidedAt = by, time.Unix(now.Unix(), 0).UTC()
		}
	}
	if after == before {
		return after, nil
	}
	after.UpdatedAt = time.Unix(now.Unix(), 0).UTC()
	var decidedBy, decidedAt sql.NullInt64
	if after.DecidedBy != 0 {
		decidedBy = sql.NullInt64{Int64: after.DecidedBy, Valid: true}
	}
	if !after.DecidedAt.IsZero() {
		decidedAt = sql.NullInt64{Int64: after.DecidedAt.Unix(), Valid: true}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE events_requests
SET level = ?, public = ?, status = ?, decided_by = ?, decided_at = ?, updated_at = ? WHERE id = ?`,
		after.Level, after.Public, after.Status, decidedBy, decidedAt, now.Unix(), after.ID); err != nil {
		return Request{}, fmt.Errorf("events: change request %d: %w", after.ID, err)
	}
	return after, nil
}

// ByManageToken is the request a manage token is for.
func (r *Repo) ByManageToken(ctx context.Context, token string) (Request, error) {
	q, err := scanRequest(r.db.QueryRowContext(ctx, `SELECT `+requestColumns+` FROM events_requests
WHERE id = (SELECT request_id FROM events_manage_tokens WHERE hash = ?)`, tokenHash(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return Request{}, ErrBadLink
	}
	if err != nil {
		return Request{}, fmt.Errorf("events: manage token: %w", err)
	}
	return q, nil
}

// Manage makes a change the friend asked for on their manage page: "tag_along" or "interested"
// (switch level), "public" or "private", "withdraw", or "rejoin" (undo a withdrawal).
func (r *Repo) Manage(ctx context.Context, id int64, action string, now time.Time) (Change, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Change{}, err
	}
	defer func() { _ = tx.Rollback() }()
	q, err := getRequest(ctx, tx, id)
	if err != nil {
		return Change{}, err
	}
	if err := eventOpen(ctx, tx, q.EventID, now); err != nil {
		return Change{}, err
	}
	c := Change{Before: q, After: q}
	switch action {
	case "public", "private":
		c.After.Public = action == "public"
	case string(TagAlong), string(Interested):
		c.After.Level = Level(action)
		if q.Live() && c.After.Level != q.Level {
			if c.After.Status, err = r.settle(ctx, tx, c.After, now); err != nil {
				return Change{}, err
			}
		}
	case "withdraw":
		c.After.Status = Withdrawn
	case "rejoin":
		if !q.Live() {
			if c.After.Status, err = r.settle(ctx, tx, q, now); err != nil {
				return Change{}, err
			}
		}
	default:
		return Change{}, ErrBadAction
	}
	if c.After, err = save(ctx, tx, c.Before, c.After, 0, now); err != nil {
		return Change{}, err
	}
	return c, tx.Commit()
}

// Requests is everyone who asked to come to event id, in every state, first asked first.
func (r *Repo) Requests(ctx context.Context, eventID int64) ([]Request, error) {
	return r.requests(ctx, `WHERE q.event_id = ? ORDER BY q.created_at, q.id`, eventID)
}

// Turnout is who is coming to an event, as anyone may see it: no names, only the initials of the
// people who chose to show them.
type Turnout struct {
	// Initials are the upper-cased first letters of the public, coming requests' names.
	Initials   []string
	TagAlong   int
	Interested int
}

// Counts is the turnout in words: "3 tagging along, 2 interested".
func (t Turnout) Counts() string {
	var parts []string
	if t.TagAlong > 0 {
		parts = append(parts, fmt.Sprintf("%d tagging along", t.TagAlong))
	}
	if t.Interested > 0 {
		parts = append(parts, fmt.Sprintf("%d interested", t.Interested))
	}
	return strings.Join(parts, ", ")
}

// initial is the upper-cased first letter of name.
func initial(name string) string {
	for _, c := range name {
		if unicode.IsLetter(c) || unicode.IsDigit(c) {
			return strings.ToUpper(string(c))
		}
	}
	return "?"
}

// Turnouts is the turnout of each of the events ids.
func (r *Repo) Turnouts(ctx context.Context, ids []int64) (map[int64]Turnout, error) {
	out := map[int64]Turnout{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := r.db.QueryContext(ctx, `SELECT event_id, name, level, public FROM events_requests
WHERE status = 'approved' AND event_id IN (?`+strings.Repeat(", ?", len(ids)-1)+`) ORDER BY confirmed_at, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("events: turnouts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var name string
		var level Level
		var public bool
		if err := rows.Scan(&id, &name, &level, &public); err != nil {
			return nil, fmt.Errorf("events: turnouts: %w", err)
		}
		t := out[id]
		if level == TagAlong {
			t.TagAlong++
		} else {
			t.Interested++
		}
		if public {
			t.Initials = append(t.Initials, initial(name))
		}
		out[id] = t
	}
	return out, rows.Err()
}

// Allow is whether one more attempt may be made under each of keys ("ip:192.0.2.1",
// "email:sam@example.com") when each allows limit per window, and records it if so.
func (r *Repo) Allow(ctx context.Context, keys []string, limit int, window time.Duration, now time.Time) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	since := now.Add(-window).Unix()
	if _, err := tx.ExecContext(ctx, `DELETE FROM events_attempts WHERE at <= ?`, since); err != nil {
		return false, err
	}
	for _, k := range keys {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM events_attempts WHERE key = ? AND at > ?`,
			tokenHash(k), since).Scan(&n); err != nil {
			return false, err
		}
		if n >= limit {
			return false, nil
		}
	}
	for _, k := range keys {
		if _, err := tx.ExecContext(ctx, `INSERT INTO events_attempts (key, at) VALUES (?, ?)`, tokenHash(k), now.Unix()); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// validName is whether name (trimmed) is fit to show the hosts and put in an email header.
func validName(name string) bool {
	if name == "" || utf8.RuneCountInString(name) > maxName {
		return false
	}
	for _, c := range name {
		if unicode.IsControl(c) {
			return false
		}
	}
	return true
}
