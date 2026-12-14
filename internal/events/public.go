package events

import (
	"errors"
	"net/http"
	"strconv"
)

// recently is how many past events the events page shows.
const recently = 5

type listPage struct {
	Meta     meta
	Upcoming []card
	Past     []card
}

// list is /events/: what's coming up, and what has been.
func (a *App) list(w http.ResponseWriter, r *http.Request) {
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
	if len(upcoming) > 0 && upcoming[0].Image != "" {
		m.Image = a.absolute(imagePath(upcoming[0].Image))
	}
	p := listPage{Meta: m, Upcoming: a.cards(upcoming), Past: a.cards(past)}
	for _, list := range [][]card{p.Upcoming, p.Past} {
		for i := range list {
			list[i].CanEdit = m.Host != ""
		}
	}
	a.render(w, r, http.StatusOK, "list", p)
}

type eventPage struct {
	Meta  meta
	Event card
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
	c := a.card(e)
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
	m := a.meta(r, e.Title, description)
	if e.Image != "" {
		m.Image = a.absolute(imagePath(e.Image))
	}
	a.render(w, r, http.StatusOK, "event", eventPage{Meta: m, Event: c})
}

// imagePath is where an event's image is served.
func imagePath(name string) string { return "/events/images/" + name }
