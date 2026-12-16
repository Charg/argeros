package events

import (
	"net/http"
	"time"
)

// calendarPage is /events/?view=calendar: a month as a wall calendar.
type calendarPage struct {
	Meta meta
	// Month is the month's name, "December 2026"; Prev and Next are the months either side,
	// "2026-11".
	Month, Prev, Next string
	// Weeks are the grid's rows, Monday first, with the days either side of the month.
	Weeks [][]calendarDay
	// Days are the month's days that have events, for narrow screens.
	Days []calendarDay
}

type calendarDay struct {
	// Day is the day of the month; Anchor its id in the list of days, "d-2026-12-17"; Label the
	// day in words, "Thursday 17 December".
	Day           int
	Anchor, Label string
	// Out is a day of the month before or after.
	Out, Today, Past bool
	Events           []card
}

// calendarView shows the month the request's month=YYYY-MM names, or this month.
func (a *App) calendarView(w http.ResponseWriter, r *http.Request) {
	today := a.now().In(a.loc)
	first := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, a.loc)
	if m, err := time.ParseInLocation("2006-01", r.URL.Query().Get("month"), a.loc); err == nil {
		first = m
	}
	// The grid runs from the Monday on or before the 1st to the Sunday on or after the last day.
	start := first.AddDate(0, 0, -((int(first.Weekday()) + 6) % 7))
	next := first.AddDate(0, 1, 0)
	end := next.AddDate(0, 0, (7-int(next.Weekday())+1)%7)

	events, err := a.repo.Between(r.Context(), start, end)
	if err != nil {
		a.fail(w, r, "listing the month's events", err)
		return
	}
	byDay := map[string][]card{}
	for _, e := range events {
		key := e.Start.In(a.loc).Format(time.DateOnly)
		byDay[key] = append(byDay[key], a.card(e))
	}

	todayKey := today.Format(time.DateOnly)
	p := calendarPage{
		Meta:  a.meta(r, first.Format("January 2006")+" · What we're up to", "What Chris and Grace are up to. Come along!"),
		Month: first.Format("January 2006"),
		Prev:  first.AddDate(0, -1, 0).Format("2006-01"),
		Next:  next.Format("2006-01"),
	}
	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		key := d.Format(time.DateOnly)
		day := calendarDay{
			Day: d.Day(), Anchor: "d-" + key, Label: d.Format("Monday 2 January"),
			Out: d.Month() != first.Month(), Today: key == todayKey, Past: key < todayKey,
			Events: byDay[key],
		}
		if d.Weekday() == time.Monday {
			p.Weeks = append(p.Weeks, nil)
		}
		p.Weeks[len(p.Weeks)-1] = append(p.Weeks[len(p.Weeks)-1], day)
		if !day.Out && len(day.Events) > 0 {
			p.Days = append(p.Days, day)
		}
	}
	a.render(w, r, http.StatusOK, "calendar", p)
}
