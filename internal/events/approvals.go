package events

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"argeros.net/internal/site"
)

var (
	// ErrNotHost is a host acting on a request for an event they don't host.
	ErrNotHost = errors.New("events: not one of the event's hosts")
	// ErrFull is an approval past the event's capacity.
	ErrFull = errors.New("events: the event is full")
)

// isHost reports whether host hosts event id.
func isHost(ctx context.Context, db querier, eventID, hostID int64) (bool, error) {
	var ok bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM events_hosts WHERE event_id = ? AND host_id = ?)`,
		eventID, hostID).Scan(&ok)
	return ok, err
}

// orErr is err, or else fallback.
func orErr(err, fallback error) error {
	if err != nil {
		return err
	}
	return fallback
}

// Decide is a host's decision on request id: "approve", "decline", or "trust" (approve, and add the
// friend to the trusted list). Only one of the event's hosts may decide; an approval needs room.
func (r *Repo) Decide(ctx context.Context, id int64, host site.Host, action string, now time.Time) (Change, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Change{}, err
	}
	defer func() { _ = tx.Rollback() }()
	q, err := getRequest(ctx, tx, id)
	if err != nil {
		return Change{}, err
	}
	if ok, err := isHost(ctx, tx, q.EventID, host.ID); err != nil || !ok {
		return Change{}, orErr(err, ErrNotHost)
	}
	if err := eventOpen(ctx, tx, q.EventID, now); err != nil {
		return Change{}, err
	}
	c := Change{Before: q, After: q}
	switch action {
	case "trust":
		if !q.Live() {
			return Change{}, ErrBadAction
		}
		if err := trust(ctx, tx, q.Email, q.Name, host.ID, now); err != nil {
			return Change{}, err
		}
		if q.Level == TagAlong {
			c.After.Status = Approved
		}
	case "approve", "decline":
		if q.Level != TagAlong || !q.Live() {
			return Change{}, ErrBadAction
		}
		c.After.Status = map[string]RequestStatus{"approve": Approved, "decline": Declined}[action]
	default:
		return Change{}, ErrBadAction
	}
	if c.After.Status == Approved && q.Status != Approved && q.Level == TagAlong {
		if room, err := hasRoom(ctx, tx, q); err != nil || !room {
			return Change{}, orErr(err, ErrFull)
		}
	}
	if c.After, err = save(ctx, tx, c.Before, c.After, host.ID, now); err != nil {
		return Change{}, err
	}
	return c, tx.Commit()
}

// Trusted is a friend whose tag-alongs are approved without a host.
type Trusted struct {
	Email, Name string
	// AddedBy is the name of the host who added them.
	AddedBy string
	AddedAt time.Time
}

func trust(ctx context.Context, db querier, email, name string, hostID int64, now time.Time) error {
	_, err := db.ExecContext(ctx, `INSERT INTO events_trusted (email, name, added_by, added_at) VALUES (?, ?, ?, ?)
ON CONFLICT (email) DO UPDATE SET name = excluded.name`, strings.ToLower(email), name, hostID, now.Unix())
	if err != nil {
		return fmt.Errorf("events: trust: %w", err)
	}
	return nil
}

// Trust adds a friend to the trusted list, or renames them.
func (r *Repo) Trust(ctx context.Context, email, name string, hostID int64, now time.Time) error {
	return trust(ctx, r.db, email, name, hostID, now)
}

// Untrust takes a friend off the trusted list.
func (r *Repo) Untrust(ctx context.Context, email string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM events_trusted WHERE email = ?`, strings.ToLower(email))
	return err
}

// TrustedFriends is the trusted list, by name.
func (r *Repo) TrustedFriends(ctx context.Context) ([]Trusted, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT t.email, t.name, COALESCE(h.name, ''), t.added_at
FROM events_trusted t LEFT JOIN hosts_hosts h ON h.id = t.added_by ORDER BY t.name COLLATE NOCASE, t.email`)
	if err != nil {
		return nil, fmt.Errorf("events: trusted: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []Trusted
	for rows.Next() {
		var t Trusted
		var at int64
		if err := rows.Scan(&t.Email, &t.Name, &t.AddedBy, &at); err != nil {
			return nil, err
		}
		t.AddedAt = time.Unix(at, 0).UTC()
		list = append(list, t)
	}
	return list, rows.Err()
}

// Inbox is the tag-alongs waiting for host on events still to come, newest first.
func (r *Repo) Inbox(ctx context.Context, hostID int64, now time.Time) ([]Request, error) {
	return r.requests(ctx, `JOIN events_events e ON e.id = q.event_id
JOIN events_hosts eh ON eh.event_id = e.id AND eh.host_id = ?
WHERE q.status = 'pending' AND e.status = 'scheduled' AND e.starts_at >= ?
ORDER BY q.updated_at DESC, q.id DESC`, hostID, now.Add(-UpcomingGrace).Unix())
}

// requests is the requests q that the rest of a query (joins, WHERE, ORDER BY) picks.
func (r *Repo) requests(ctx context.Context, rest string, args ...any) ([]Request, error) {
	cols := strings.Split(requestColumns, ", ")
	for i, c := range cols {
		cols[i] = "q." + c
	}
	rows, err := r.db.QueryContext(ctx, "SELECT "+strings.Join(cols, ", ")+" FROM events_requests q "+rest, args...)
	if err != nil {
		return nil, fmt.Errorf("events: requests: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []Request
	for rows.Next() {
		q, err := scanRequest(rows)
		if err != nil {
			return nil, fmt.Errorf("events: requests: %w", err)
		}
		list = append(list, q)
	}
	return list, rows.Err()
}

// EventHosts are event id's hosts, with their emails, to notify.
func (r *Repo) EventHosts(ctx context.Context, eventID int64) ([]site.Host, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT h.id, h.name, h.email FROM events_hosts eh
JOIN hosts_hosts h ON h.id = eh.host_id WHERE eh.event_id = ? ORDER BY h.id`, eventID)
	if err != nil {
		return nil, fmt.Errorf("events: hosts of %d: %w", eventID, err)
	}
	defer func() { _ = rows.Close() }()
	var hosts []site.Host
	for rows.Next() {
		var h site.Host
		if err := rows.Scan(&h.ID, &h.Name, &h.Email); err != nil {
			return nil, err
		}
		hosts = append(hosts, h)
	}
	return hosts, rows.Err()
}

// approved reports whether c approved a tag-along.
func approved(c Change) bool {
	return c.After.Level == TagAlong && c.After.Status == Approved &&
		(c.Before.Level != TagAlong || c.Before.Status != Approved)
}

// changed sends the emails a change to a request calls for. by is the host who made it, the zero
// Host for the friend themselves. A friend's change that leaves a tag-along pending tells the
// event's hosts, and so does a trusted friend's automatic approval; declining tells no one.
func (a *App) changed(ctx context.Context, c Change, by site.Host) error {
	toHosts := by.ID == 0 && ((c.After.Status == Pending && c.Before.Status != Pending) || approved(c))
	toFriend := approved(c)
	if !toHosts && !toFriend {
		return nil
	}
	e, err := a.repo.Get(ctx, c.After.EventID)
	if err != nil {
		return err
	}
	var errs []error
	if toHosts {
		hosts, err := a.repo.EventHosts(ctx, e.ID)
		if err != nil {
			return err
		}
		for _, h := range hosts {
			errs = append(errs, a.send(ctx, a.hostNotice(e.Public, c.After, h)))
		}
	}
	if toFriend {
		errs = append(errs, a.welcome(ctx, e, c.After, by))
	}
	return errors.Join(errs...)
}

// welcome tells a friend their tag-along is approved.
func (a *App) welcome(context.Context, Event, Request, site.Host) error { return nil }

// hostNotice tells host h about a new pending tag-along, or a trusted friend's automatic approval.
func (a *App) hostNotice(e Public, q Request, h site.Host) email {
	m := email{
		To:     address(h.Name, h.Email),
		Facts:  a.eventFacts(e),
		Button: &emailLink{Text: "Approve or decline", URL: a.absolute("/events/admin/requests")},
		Why:    "You got this because you host " + oneLine(e.Title) + " on argeros.net.",
	}
	if q.Status == Approved {
		m.Subject = q.Name + " is tagging along to " + e.Title
		m.Paragraphs = []string{q.Name + " (" + q.Email + ") is on your trusted list, so they're tagging along to " +
			e.Title + " without waiting for you, and have the meeting details."}
		m.Button = &emailLink{Text: "See who's coming", URL: a.absolute("/events/admin/" + strconv.FormatInt(e.ID, 10) + "#people")}
		return m
	}
	m.Subject = q.Name + " would like to tag along to " + e.Title
	m.Paragraphs = []string{q.Name + " (" + q.Email + ") would like to tag along to " + e.Title + "."}
	return m
}

// person is a request as the hosts' pages show it.
type person struct {
	Request
	// Event is the request's event, on the inbox; nil on the event's own page.
	Event *card
	// DecidedBy is the name of the host who approved or declined it, "" for none.
	DecidedBy string
	Trusted   bool
	// CanAct shows the signed-in host the actions: they host the event, and it is still open.
	CanAct bool
	// Back is where an action returns to: "inbox", or the event's page.
	Back string
}

// Words is where the request is, for the hosts.
func (p person) Words() string {
	switch {
	case p.Status == Unconfirmed:
		return "Hasn't confirmed their email yet"
	case p.Status == Withdrawn:
		return "Withdrew"
	case p.Level == Interested:
		return "Interested"
	case p.Status == Pending:
		return "Would like to tag along"
	case p.Status == Approved && p.DecidedBy == "":
		return "Tagging along: approved automatically (trusted)"
	case p.Status == Approved:
		return "Tagging along: approved by " + p.DecidedBy
	case p.DecidedBy != "":
		return "Declined by " + p.DecidedBy
	}
	return "Declined"
}

// Decidable reports whether a host can approve or decline the request.
func (p person) Decidable() bool { return p.Level == TagAlong && p.Live() }

// people are requests as host's pages show them, with their events if withEvents.
func (a *App) people(ctx context.Context, list []Request, host site.Host, back string, withEvents bool) ([]person, error) {
	hosts, err := a.repo.Hosts(ctx)
	if err != nil {
		return nil, err
	}
	names := map[int64]string{}
	for _, h := range hosts {
		names[h.ID] = h.Name
	}
	trusted, err := a.repo.TrustedFriends(ctx)
	if err != nil {
		return nil, err
	}
	isTrusted := map[string]bool{}
	for _, t := range trusted {
		isTrusted[t.Email] = true
	}
	events := map[int64]*card{}
	out := make([]person, len(list))
	for i, q := range list {
		c, ok := events[q.EventID]
		if !ok {
			e, err := a.repo.GetPublic(ctx, q.EventID)
			if err != nil {
				return nil, err
			}
			cc := a.card(e)
			c = &cc
			events[q.EventID] = c
		}
		p := person{Request: q, DecidedBy: names[q.DecidedBy], Trusted: isTrusted[q.Email], Back: back}
		p.CanAct = c.Public.Open(a.now()) && slices.ContainsFunc(c.Hosts, func(h Host) bool { return h.ID == host.ID })
		if withEvents {
			p.Event = c
		}
		out[i] = p
	}
	return out, nil
}

type inboxPage struct {
	Meta    meta
	Waiting []person
}

// inbox is /events/admin/requests: the tag-alongs waiting for the signed-in host.
func (a *App) inbox(w http.ResponseWriter, r *http.Request) {
	host, _ := a.deps.Hosts.Current(r)
	list, err := a.repo.Inbox(r.Context(), host.ID, a.now())
	if err != nil {
		a.fail(w, r, "listing requests", err)
		return
	}
	p := inboxPage{Meta: a.meta(r, "Requests", "")}
	if p.Waiting, err = a.people(r.Context(), list, host, "inbox", true); err != nil {
		a.fail(w, r, "listing requests", err)
		return
	}
	a.render(w, r, http.StatusOK, "requests", p)
}

// decide is POST /events/admin/requests/{rid}/decide: a host approves, approves and trusts, or
// declines a request. Declining tells the friend nothing.
func (a *App) decide(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
	if err != nil || id <= 0 {
		a.notFound(w, r)
		return
	}
	host, _ := a.deps.Hosts.Current(r)
	action := r.PostFormValue("action")
	c, err := a.repo.Decide(r.Context(), id, host, action, a.now())
	switch {
	case errors.Is(err, ErrBadLink):
		a.notFound(w, r)
		return
	case errors.Is(err, ErrNotHost):
		a.message(w, r, http.StatusForbidden, "Not your event", nil, "Only the event's hosts can decide who comes.")
		return
	case errors.Is(err, ErrFull):
		a.full(w, r, id)
		return
	case errors.Is(err, ErrClosed):
		a.message(w, r, http.StatusConflict, "Too late", nil, "That event is cancelled or has passed.")
		return
	case errors.Is(err, ErrBadAction):
		http.Error(w, "that request can't take that action", http.StatusBadRequest)
		return
	case err != nil:
		a.fail(w, r, "deciding a request", err)
		return
	}
	a.logger.InfoContext(r.Context(), "host decided a request", "host", host.Name, "request", id,
		"action", action, "status", c.After.Status)
	if err := a.changed(r.Context(), c, host); err != nil {
		a.logger.ErrorContext(r.Context(), "sending notices", "err", err)
	}
	back := "/events/admin/requests"
	if r.PostFormValue("back") != "inbox" {
		back = "/events/admin/" + strconv.FormatInt(c.After.EventID, 10) + "#people"
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// full refuses an approval of request id past its event's capacity.
func (a *App) full(w http.ResponseWriter, r *http.Request, id int64) {
	q, err := getRequest(r.Context(), a.repo.db, id)
	if err != nil {
		a.fail(w, r, "reading a request", err)
		return
	}
	e, err := a.repo.GetPublic(r.Context(), q.EventID)
	if err != nil {
		a.fail(w, r, "reading an event", err)
		return
	}
	a.message(w, r, http.StatusConflict, "It's full", &e,
		fmt.Sprintf("%s is full: all %d places are taken. Raise its capacity, or decline someone first.", e.Title, e.Capacity))
}

type trustedPage struct {
	Meta    meta
	Trusted []Trusted
	Add     askForm
	Errors  Invalid
}

// trusted is /events/admin/trusted: the friends whose tag-alongs need no host.
func (a *App) trusted(w http.ResponseWriter, r *http.Request) {
	a.renderTrusted(w, r, http.StatusOK, askForm{}, nil)
}

func (a *App) renderTrusted(w http.ResponseWriter, r *http.Request, status int, f askForm, invalid Invalid) {
	list, err := a.repo.TrustedFriends(r.Context())
	if err != nil {
		a.fail(w, r, "listing trusted friends", err)
		return
	}
	a.render(w, r, status, "trusted", trustedPage{Meta: a.meta(r, "Trusted friends", ""), Trusted: list, Add: f, Errors: invalid})
}

// addTrusted is POST /events/admin/trusted: a host adds a friend to the trusted list.
func (a *App) addTrusted(w http.ResponseWriter, r *http.Request) {
	f, invalid := readAsk(r)
	if len(invalid) > 0 {
		a.renderTrusted(w, r, http.StatusUnprocessableEntity, f, invalid)
		return
	}
	host, _ := a.deps.Hosts.Current(r)
	if err := a.repo.Trust(r.Context(), f.Email, f.Name, host.ID, a.now()); err != nil {
		a.fail(w, r, "trusting a friend", err)
		return
	}
	a.logger.InfoContext(r.Context(), "host trusted a friend", "host", host.Name)
	http.Redirect(w, r, "/events/admin/trusted", http.StatusSeeOther)
}

// removeTrusted is POST /events/admin/trusted/remove: a host takes a friend off the list.
func (a *App) removeTrusted(w http.ResponseWriter, r *http.Request) {
	if err := a.repo.Untrust(r.Context(), r.PostFormValue("email")); err != nil {
		a.fail(w, r, "untrusting a friend", err)
		return
	}
	host, _ := a.deps.Hosts.Current(r)
	a.logger.InfoContext(r.Context(), "host untrusted a friend", "host", host.Name)
	http.Redirect(w, r, "/events/admin/trusted", http.StatusSeeOther)
}
