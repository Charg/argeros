package events

import (
	"errors"
	"net/http"
	"strconv"
)

// recently is how many past events the events page shows.
const recently = 5

type listPage struct {
	Meta meta
	// Next is the soonest upcoming event, shown big; nil when nothing is coming up.
	Next *card
	// Months are the other upcoming events, by month.
	Months []month
	Past   []card
}

// list is /events/: what's coming up, and what has been.
func (a *App) list(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("view") == "calendar" {
		a.calendarView(w, r)
		return
	}
	now := a.now()
	upcoming, err := a.repo.Upcoming(r.Context(), now)
	if err != nil {
		a.fail(w, r, "listing upcoming events", err)
		return
	}
	past, err := a.repo.Past(r.Context(), now, recently)
	if err != nil {
		a.fail(w, r, "listing past events", err)
		return
	}
	m := a.meta(r, "What we're up to", "What Chris and Grace are up to. Come along!")
	// The page's image is the next event's that is still on.
	for _, e := range upcoming {
		if !e.Cancelled() {
			if e.Image != "" {
				m.Image = a.absolute(imagePath(e.Image))
			}
			break
		}
	}
	cards, pastCards := a.cards(upcoming), a.cards(past)
	var ids []int64
	for _, list := range [][]card{cards, pastCards} {
		for _, c := range list {
			ids = append(ids, c.ID)
		}
	}
	turnouts, err := a.repo.Turnouts(r.Context(), ids)
	if err != nil {
		a.fail(w, r, "counting who's coming", err)
		return
	}
	for _, list := range [][]card{cards, pastCards} {
		for i := range list {
			list[i].CanEdit = m.Host != ""
			list[i].Turnout = turnouts[list[i].ID]
			list[i].Open = list[i].Public.Open(now)
		}
	}
	p := listPage{Meta: m, Past: pastCards}
	if len(cards) > 0 {
		p.Next = &cards[0]
		p.Months = a.byMonth(cards[1:])
	}
	a.render(w, r, http.StatusOK, "list", p)
}

type eventPage struct {
	Meta  meta
	Event card
	// Ask is the tag-along form's values; AskOpen shows it unfolded.
	Ask     askForm
	AskOpen bool
	Errors  Invalid
}

// event is /events/{id}: one event, to share.
func (a *App) event(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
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
	a.renderEvent(w, r, http.StatusOK, e, remembered(r), nil)
}

// renderEvent shows event e's page, with the tag-along form holding f and what is wrong with it.
func (a *App) renderEvent(w http.ResponseWriter, r *http.Request, status int, e Public, f askForm, invalid Invalid) {
	turnouts, err := a.repo.Turnouts(r.Context(), []int64{e.ID})
	if err != nil {
		a.fail(w, r, "counting who's coming", err)
		return
	}
	c := a.card(e)
	c.Turnout = turnouts[e.ID]
	c.Open = e.Open(a.now())
	description := c.When
	if c.VenueName != "" {
		description += " · " + c.VenueName
	}
	if e.Cancelled() {
		description = "Cancelled · " + description
	}
	if e.Blurb != "" {
		description += ". " + e.Blurb
	}
	m := a.meta(r, e.Name(), description)
	if e.Image != "" {
		m.Image = a.absolute(imagePath(e.Image))
	}
	a.render(w, r, status, "event", eventPage{
		Meta: m, Event: c, Ask: f, Errors: invalid,
		AskOpen: len(invalid) > 0 || r.URL.Query().Has("ask"),
	})
}

// imagePath is where an event's image is served.
func imagePath(name string) string { return "/events/images/" + name }
