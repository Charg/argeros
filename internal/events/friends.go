package events

import (
	"errors"
	"net/http"
	netmail "net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	"argeros.net/internal/site"
)

const (
	maxName  = 100
	maxEmail = 254
	// asksPerHour is how many requests one IP address, or one email address, may make in an hour.
	asksPerHour = 5
	// friendCookie remembers a friend's name and email, to fill in the form next time.
	friendCookie = "events_friend"
	// honeypot is a form field people never see, so only bots fill it in.
	honeypot = "website"
)

// askForm is the tag-along form, as the friend filled it in.
type askForm struct {
	Name, Email string
	Level       Level
	Public      bool
}

// readAsk is the tag-along form in r, and what is wrong with it.
func readAsk(r *http.Request) (askForm, Invalid) {
	f := askForm{
		Name:   strings.TrimSpace(r.PostFormValue("name")),
		Email:  strings.ToLower(strings.TrimSpace(r.PostFormValue("email"))),
		Level:  Level(r.PostFormValue("level")),
		Public: r.PostFormValue("public") != "",
	}
	invalid := Invalid{}
	if f.Level != Interested {
		f.Level = TagAlong
	}
	if !validName(f.Name) {
		invalid["name"] = "Your name, up to 100 letters."
	}
	if a, err := netmail.ParseAddress(f.Email); err != nil || a.Address != f.Email || len(f.Email) > maxEmail || !strings.Contains(f.Email, "@") {
		invalid["email"] = "That doesn't look like an email address."
	}
	return f, invalid
}

// remembered is the name and email the friend cookie holds.
func remembered(r *http.Request) askForm {
	f := askForm{Level: TagAlong}
	c, err := r.Cookie(friendCookie)
	if err != nil {
		return f
	}
	v, err := url.ParseQuery(c.Value)
	if err != nil {
		return f
	}
	f.Name, f.Email = v.Get("name"), v.Get("email")
	return f
}

func remember(w http.ResponseWriter, f askForm) {
	http.SetCookie(w, &http.Cookie{
		Name:     friendCookie,
		Value:    url.Values{"name": {f.Name}, "email": {f.Email}}.Encode(),
		Path:     "/events/",
		MaxAge:   int(365 * 24 * time.Hour / time.Second),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

// eventID is the event the request's {id} names, or false.
func eventID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

type messagePage struct {
	Meta  meta
	Lines []string
	Event *card
}

// message is a page that says lines.
func (a *App) message(w http.ResponseWriter, r *http.Request, status int, title string, e *Public, lines ...string) {
	p := messagePage{Meta: a.meta(r, title, ""), Lines: lines}
	p.Meta.URL = ""
	if e != nil {
		c := a.card(*e)
		p.Event = &c
	}
	a.render(w, r, status, "message", p)
}

// ask is POST /events/ask/{id}: a friend asks to come. They are emailed a link to confirm it.
func (a *App) ask(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	id, ok := eventID(r)
	if !ok {
		a.notFound(w, r)
		return
	}
	e, err := a.repo.GetPublic(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		a.notFound(w, r)
		return
	}
	if err != nil {
		a.fail(w, r, "reading an event", err)
		return
	}
	now := a.now()
	if !e.Open(now) {
		a.closed(w, r, e)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	if r.PostFormValue(honeypot) != "" {
		a.logger.InfoContext(r.Context(), "dropped a request: the honeypot was filled in", "event", id)
		a.sent(w, r, e)
		return
	}
	f, invalid := readAsk(r)
	if len(invalid) > 0 {
		a.renderEvent(w, r, http.StatusUnprocessableEntity, e, f, invalid)
		return
	}
	allowed, err := a.repo.Allow(r.Context(), []string{"ip:" + site.ClientIP(r).String(), "email:" + f.Email},
		asksPerHour, time.Hour, now)
	if err != nil {
		a.fail(w, r, "rate limiting a request", err)
		return
	}
	if !allowed {
		a.logger.InfoContext(r.Context(), "refused a request: too many", "event", id)
		a.message(w, r, http.StatusTooManyRequests, "Slow down", &e,
			"That's a lot of asking from here. Try again in an hour.")
		return
	}
	q, confirm, manage, err := a.repo.Ask(r.Context(), id, f.Name, f.Email, f.Level, f.Public, now)
	if errors.Is(err, ErrClosed) {
		a.closed(w, r, e)
		return
	}
	if err != nil {
		a.fail(w, r, "recording a request", err)
		return
	}
	m := a.confirmEmail(e, q, confirm)
	if confirm == "" {
		m = a.manageEmail(e, q, manage)
	}
	if err := a.send(r.Context(), m); err != nil {
		a.fail(w, r, "emailing a friend", err)
		return
	}
	a.logger.InfoContext(r.Context(), "friend asked to come", "event", id, "request", q.ID, "level", q.Level)
	remember(w, f)
	a.sent(w, r, e)
}

// sent says to check for the confirmation email. A dropped request gets it too.
func (a *App) sent(w http.ResponseWriter, r *http.Request, e Public) {
	a.message(w, r, http.StatusOK, "Check your email", &e,
		"Check your email: we've sent you a link to confirm. It works for 48 hours.",
		"Nothing happens until you click it.")
}

func (a *App) closed(w http.ResponseWriter, r *http.Request, e Public) {
	line := "This event has passed, so it's too late to ask."
	if e.Cancelled() {
		line = "This event is cancelled."
	}
	a.message(w, r, http.StatusConflict, e.Title, &e, line)
}

// badLink is the page for a confirmation or manage link that doesn't work.
func (a *App) badLink(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrExpired):
		a.message(w, r, http.StatusGone, "Link expired", nil,
			"That link has expired. Ask again from the event's page and we'll send a new one.")
	case errors.Is(err, ErrBadLink), errors.Is(err, ErrNotFound):
		a.message(w, r, http.StatusNotFound, "Link not found", nil,
			"That link doesn't work. If you asked more than once, use the newest email.")
	default:
		a.fail(w, r, "following a link", err)
	}
}

type confirmPage struct {
	Meta    meta
	Event   card
	Request Request
	Token   string
}

// confirmation is GET /events/c/{token}: a button to confirm a request. Confirming is a POST, so
// a mail scanner that opens links doesn't confirm it.
func (a *App) confirmation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	q, err := a.repo.Confirmation(r.Context(), r.PathValue("token"), a.now())
	if err != nil {
		a.badLink(w, r, err)
		return
	}
	e, err := a.repo.GetPublic(r.Context(), q.EventID)
	if err != nil {
		a.badLink(w, r, err)
		return
	}
	if !e.Open(a.now()) {
		a.closed(w, r, e)
		return
	}
	m := a.meta(r, "Confirm", "")
	m.URL = ""
	a.render(w, r, http.StatusOK, "confirm", confirmPage{Meta: m, Event: a.card(e), Request: q, Token: r.PathValue("token")})
}

// confirm is POST /events/c/{token}: the friend confirms, and lands on their manage page.
func (a *App) confirm(w http.ResponseWriter, r *http.Request) {
	c, err := a.repo.Confirm(r.Context(), r.PathValue("token"), a.now())
	if errors.Is(err, ErrClosed) {
		if q, err := a.repo.Confirmation(r.Context(), r.PathValue("token"), a.now()); err == nil {
			if e, err := a.repo.GetPublic(r.Context(), q.EventID); err == nil {
				a.closed(w, r, e)
				return
			}
		}
	}
	if err != nil {
		a.badLink(w, r, err)
		return
	}
	a.logger.InfoContext(r.Context(), "friend confirmed", "event", c.After.EventID, "request", c.After.ID, "status", c.After.Status)
	if err := a.changed(r, c); err != nil {
		a.logger.ErrorContext(r.Context(), "sending notices", "err", err)
	}
	http.Redirect(w, r, "/events/r/"+c.Manage, http.StatusSeeOther)
}

// changed sends what a change to a request calls for.
func (a *App) changed(_ *http.Request, _ Change) error { return nil }

type managePage struct {
	Meta    meta
	Event   card
	Request Request
	Token   string
	State   string
	Open    bool
}

// manage is GET /events/r/{token}: a friend's own request, to change or withdraw.
func (a *App) manage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	q, err := a.repo.ByManageToken(r.Context(), r.PathValue("token"))
	if err != nil {
		a.badLink(w, r, err)
		return
	}
	e, err := a.repo.GetPublic(r.Context(), q.EventID)
	if err != nil {
		a.badLink(w, r, err)
		return
	}
	now := a.now()
	m := a.meta(r, "Your request for "+e.Title, "")
	m.URL = ""
	a.render(w, r, http.StatusOK, "manage", managePage{
		Meta: m, Event: a.card(e), Request: q, Token: r.PathValue("token"),
		State: state(e, q, now), Open: e.Open(now),
	})
}

// state is where a request is, in words for its friend. A declined tag-along reads as pending.
func state(e Public, q Request, now time.Time) string {
	switch {
	case e.Cancelled():
		return "This event is cancelled."
	case !e.Open(now):
		return "This event has passed."
	case !q.Live():
		return "You're not on the list for this one. Changed your mind? Ask again below."
	case q.Level == Interested:
		return "You're down as interested. We'll email you if anything changes."
	case q.Status == Approved:
		return "You're tagging along! The details are in your email."
	}
	return "Waiting for " + orNames(e.Hosts) + " to confirm."
}

// orNames is "Grace", "Chris or Grace".
func orNames(hosts []Host) string {
	s := hostNames(hosts)
	if i := strings.LastIndex(s, " and "); i >= 0 {
		s = s[:i] + " or " + s[i+len(" and "):]
	}
	if s == "" {
		return "us"
	}
	return s
}

// change is POST /events/r/{token}: the friend changes their request.
func (a *App) change(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	token := r.PathValue("token")
	q, err := a.repo.ByManageToken(r.Context(), token)
	if err != nil {
		a.badLink(w, r, err)
		return
	}
	c, err := a.repo.Manage(r.Context(), q.ID, r.PostFormValue("action"), a.now())
	switch {
	case errors.Is(err, ErrClosed):
		e, err := a.repo.GetPublic(r.Context(), q.EventID)
		if err != nil {
			a.fail(w, r, "reading an event", err)
			return
		}
		a.closed(w, r, e)
		return
	case errors.Is(err, ErrBadAction):
		http.Error(w, "no such change", http.StatusBadRequest)
		return
	case err != nil:
		a.fail(w, r, "changing a request", err)
		return
	}
	a.logger.InfoContext(r.Context(), "friend changed their request", "event", q.EventID, "request", q.ID,
		"level", c.After.Level, "status", c.After.Status, "public", c.After.Public)
	if err := a.changed(r, c); err != nil {
		a.logger.ErrorContext(r.Context(), "sending notices", "err", err)
	}
	http.Redirect(w, r, "/events/r/"+token, http.StatusSeeOther)
}
