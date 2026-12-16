package events

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"argeros.net/internal/site"
)

// formTime is how a datetime-local input reads and writes a time.
const formTime = "2006-01-02T15:04"

// form is the event editor's fields, as the host typed them.
type form struct {
	Title, Blurb string
	// Emoji is the chosen quick pick, or the emoji typed in, which wins.
	Emoji          string
	Start, End     string
	VenueName      string
	VenueAddress   string
	MeetingDetails string
	Capacity       string
	// Image is the stored image the event shows, "" for none.
	Image    string
	ImageAlt string
	HostIDs  []int64
	// Notify tells the people coming about changes to the time, venue or meeting details.
	Notify bool
}

type hostChoice struct {
	Host
	Checked bool
}

type formPage struct {
	Meta meta
	// ID is the event being edited, 0 for a new one.
	ID        int64
	Cancelled bool
	Form      form
	Hosts     []hostChoice
	Errors    Invalid
	// Preview is the event's public card, as it would look saved.
	Preview *card
	// People are everyone who asked to come, in every state.
	People []person
	// Coming is how many of them are coming, to offer to notify.
	Coming int
}

// emojiPicks are the editor's quick picks for an event's emoji.
var emojiPicks = []string{"🎳", "🍜", "🍕", "🎬", "🥾", "🍻", "🎲", "🎂", "🎨", "🎤", "🏖️", "🎉"}

type emojiPick struct {
	Emoji   string
	Checked bool
}

// EmojiPicks are the quick picks, with the form's emoji chosen.
func (p formPage) EmojiPicks() []emojiPick {
	picks := make([]emojiPick, len(emojiPicks))
	for i, e := range emojiPicks {
		picks[i] = emojiPick{Emoji: e, Checked: e == p.Form.Emoji}
	}
	return picks
}

// OtherEmoji is the form's emoji when it isn't a quick pick, for the field to type one in.
func (p formPage) OtherEmoji() string {
	if slices.Contains(emojiPicks, p.Form.Emoji) {
		return ""
	}
	return p.Form.Emoji
}

func (p formPage) Action() string {
	if p.ID == 0 {
		return "/events/admin/new"
	}
	return "/events/admin/" + strconv.FormatInt(p.ID, 10)
}

type adminPage struct {
	Meta     meta
	Upcoming []card
	Past     []card
}

// admin is /events/admin: every event, with links to edit and cancel them.
func (a *App) admin(w http.ResponseWriter, r *http.Request) {
	all, err := a.repo.All(r.Context())
	if err != nil {
		a.fail(w, r, "listing events", err)
		return
	}
	cutoff := a.now().Add(-UpcomingGrace)
	var p adminPage
	for _, e := range all { // latest first
		if e.Start.Before(cutoff) {
			p.Past = append(p.Past, a.card(e))
		} else {
			p.Upcoming = append(p.Upcoming, a.card(e))
		}
	}
	slices.Reverse(p.Upcoming) // soonest first
	p.Meta = a.meta(r, "Manage events", "")
	a.render(w, r, http.StatusOK, "admin", p)
}

// newEvent is the editor for a new event, hosted by whoever is signed in.
func (a *App) newEvent(w http.ResponseWriter, r *http.Request) {
	host, _ := a.deps.Hosts.Current(r)
	f := form{HostIDs: []int64{host.ID}}
	a.renderForm(w, r, http.StatusOK, formPage{Form: f}, nil)
}

// editEvent is the editor for event {id}.
func (a *App) editEvent(w http.ResponseWriter, r *http.Request) {
	e, ok := a.eventFor(w, r)
	if !ok {
		return
	}
	f := form{
		Title: e.Title, Emoji: e.Emoji, Blurb: e.Blurb, Start: e.Start.In(a.loc).Format(formTime),
		VenueName: e.VenueName, VenueAddress: e.VenueAddress, MeetingDetails: e.MeetingDetails,
		Image: e.Image, ImageAlt: e.ImageAlt, Notify: true,
	}
	if !e.End.IsZero() {
		f.End = e.End.In(a.loc).Format(formTime)
	}
	if e.Capacity > 0 {
		f.Capacity = strconv.Itoa(e.Capacity)
	}
	for _, h := range e.Hosts {
		f.HostIDs = append(f.HostIDs, h.ID)
	}
	a.renderForm(w, r, http.StatusOK, formPage{ID: e.ID, Cancelled: e.Cancelled(), Form: f}, nil)
}

// eventFor is the event the request's {id} names, or false after a 404.
func (a *App) eventFor(w http.ResponseWriter, r *http.Request) (Event, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		a.notFound(w, r)
		return Event{}, false
	}
	e, err := a.repo.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		a.notFound(w, r)
		return Event{}, false
	}
	if err != nil {
		a.fail(w, r, "reading an event", err)
		return Event{}, false
	}
	return e, true
}

// renderForm shows the editor p, with a preview of the event as draft d, when there is one.
func (a *App) renderForm(w http.ResponseWriter, r *http.Request, status int, p formPage, d *Draft) {
	hosts, err := a.repo.Hosts(r.Context())
	if err != nil {
		a.fail(w, r, "listing hosts", err)
		return
	}
	for _, h := range hosts {
		p.Hosts = append(p.Hosts, hostChoice{Host: h, Checked: slices.Contains(p.Form.HostIDs, h.ID)})
	}
	if d == nil {
		if draft, err := a.parseForm(p.Form, hosts); err == nil {
			d = &draft
		}
	}
	if d != nil && !d.Start.IsZero() {
		pub := Public{
			ID: p.ID, Title: d.Title, Emoji: d.Emoji, Blurb: d.Blurb, Start: d.Start, End: d.End, VenueName: d.VenueName,
			VenueAddress: d.VenueAddress, Image: d.Image, ImageAlt: d.ImageAlt, Capacity: d.Capacity, Status: Scheduled,
		}
		if p.Cancelled {
			pub.Status = Cancelled
		}
		for _, h := range hosts {
			if slices.Contains(d.HostIDs, h.ID) {
				pub.Hosts = append(pub.Hosts, h)
			}
		}
		c := a.card(pub)
		p.Preview = &c
	}
	title := "New event"
	if p.ID != 0 {
		title = "Edit " + Public{Title: p.Form.Title, Emoji: p.Form.Emoji}.Name()
		list, err := a.repo.Requests(r.Context(), p.ID)
		if err != nil {
			a.fail(w, r, "listing requests", err)
			return
		}
		host, _ := a.deps.Hosts.Current(r)
		if p.People, err = a.people(r.Context(), list, host, "", false); err != nil {
			a.fail(w, r, "listing requests", err)
			return
		}
		for _, q := range list {
			if q.Coming() && !p.Cancelled {
				p.Coming++
			}
		}
	}
	p.Meta = a.meta(r, title, "")
	a.render(w, r, status, "form", p)
}

// readForm is the editor's fields in r. An uploaded image is saved, and becomes the event's.
func (a *App) readForm(r *http.Request) (form, Invalid, error) {
	invalid := Invalid{}
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var tooBig *http.MaxBytesError
		switch {
		case errors.As(err, &tooBig):
			invalid["image"] = ErrImageTooBig.Error() + "."
			return form{}, invalid, nil
		case errors.Is(err, http.ErrNotMultipart):
			if err := r.ParseForm(); err != nil {
				return form{}, nil, err
			}
		default:
			return form{}, nil, err
		}
	}
	f := form{
		Title:          strings.TrimSpace(r.PostFormValue("title")),
		Blurb:          strings.TrimSpace(r.PostFormValue("blurb")),
		Start:          r.PostFormValue("start"),
		End:            r.PostFormValue("end"),
		VenueName:      strings.TrimSpace(r.PostFormValue("venue_name")),
		VenueAddress:   strings.TrimSpace(r.PostFormValue("venue_address")),
		MeetingDetails: strings.TrimSpace(r.PostFormValue("meeting_details")),
		Capacity:       strings.TrimSpace(r.PostFormValue("capacity")),
		ImageAlt:       strings.TrimSpace(r.PostFormValue("image_alt")),
		Notify:         r.PostFormValue("notify") != "",
	}
	// The emoji typed in wins over a quick pick.
	if f.Emoji = strings.TrimSpace(r.PostFormValue("emoji")); f.Emoji == "" {
		f.Emoji = r.PostFormValue("emoji_pick")
	}
	for _, v := range r.PostForm["hosts"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			f.HostIDs = append(f.HostIDs, id)
		}
	}
	// The image the form had: the event's, or one uploaded for a preview.
	if name := r.PostFormValue("current_image"); imageName.MatchString(name) && r.PostFormValue("remove_image") == "" {
		f.Image = name
	}
	if r.MultipartForm != nil {
		if files := r.MultipartForm.File["image"]; len(files) > 0 && files[0].Size > 0 {
			file, err := files[0].Open()
			if err != nil {
				return form{}, nil, err
			}
			defer func() { _ = file.Close() }()
			name, err := saveImage(a.imageDir(), file)
			switch {
			case errors.Is(err, ErrNotImage), errors.Is(err, ErrImageTooBig):
				invalid["image"] = upperFirst(err.Error()) + "."
			case err != nil:
				return form{}, nil, err
			default:
				f.Image = name
			}
		}
	}
	return f, invalid, nil
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// parseForm is the draft f describes, or what is wrong with it. Hosts that aren't in hosts are
// dropped.
func (a *App) parseForm(f form, hosts []Host) (Draft, error) {
	invalid := Invalid{}
	d := Draft{
		Title: f.Title, Emoji: f.Emoji, Blurb: f.Blurb, VenueName: f.VenueName, VenueAddress: f.VenueAddress,
		MeetingDetails: f.MeetingDetails, Image: f.Image, ImageAlt: f.ImageAlt,
	}
	var err error
	if f.Start != "" {
		if d.Start, err = time.ParseInLocation(formTime, f.Start, a.loc); err != nil {
			invalid["start"] = "That isn't a date and time."
		}
	}
	if f.End != "" {
		if d.End, err = time.ParseInLocation(formTime, f.End, a.loc); err != nil {
			invalid["end"] = "That isn't a date and time."
		}
	}
	if f.Capacity != "" {
		if d.Capacity, err = strconv.Atoi(f.Capacity); err != nil || d.Capacity < 1 {
			invalid["capacity"] = "A number of people, or empty for no limit."
			d.Capacity = 0
		}
	}
	for _, h := range hosts {
		if slices.Contains(f.HostIDs, h.ID) {
			d.HostIDs = append(d.HostIDs, h.ID)
		}
	}
	var more Invalid
	if err := d.Validate(); errors.As(err, &more) {
		for k, v := range more {
			if invalid[k] == "" {
				invalid[k] = v
			}
		}
	}
	if len(invalid) > 0 {
		return d, invalid
	}
	return d, nil
}

// saveEvent creates (no {id}) or updates event {id} from the editor, or shows it again with a
// preview or with what is wrong.
func (a *App) saveEvent(w http.ResponseWriter, r *http.Request) {
	// The server's ReadTimeout and WriteTimeout are too short for an image from a slow connection,
	// and the write deadline runs while the body uploads.
	rc := http.NewResponseController(w)
	readBy := time.Now().Add(uploadReadTimeout)
	if err := rc.SetReadDeadline(readBy); err != nil && !errors.Is(err, http.ErrNotSupported) {
		a.fail(w, r, "extending the upload's read deadline", err)
		return
	}
	if err := rc.SetWriteDeadline(readBy.Add(uploadRespondTime)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		a.fail(w, r, "extending the upload's write deadline", err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxImageBytes+1<<20)
	var old Event
	if r.PathValue("id") != "" {
		var ok bool
		if old, ok = a.eventFor(w, r); !ok {
			return
		}
	}
	p := formPage{ID: old.ID, Cancelled: old.Cancelled()}
	f, invalid, err := a.readForm(r)
	if err != nil {
		a.fail(w, r, "reading the event form", err)
		return
	}
	p.Form = f
	hosts, err := a.repo.Hosts(r.Context())
	if err != nil {
		a.fail(w, r, "listing hosts", err)
		return
	}
	d, err := a.parseForm(f, hosts)
	if more, ok := errors.AsType[Invalid](err); ok {
		maps.Copy(invalid, more)
	}
	if len(invalid) > 0 {
		p.Errors = invalid
		a.renderForm(w, r, http.StatusUnprocessableEntity, p, &d)
		return
	}
	if r.PostFormValue("action") == "preview" {
		a.renderForm(w, r, http.StatusOK, p, &d)
		return
	}

	host, _ := a.deps.Hosts.Current(r)
	id := old.ID
	if id == 0 {
		id, err = a.repo.Create(r.Context(), d, a.now())
	} else {
		err = a.repo.Update(r.Context(), id, d, a.now())
	}
	if err != nil {
		a.fail(w, r, "saving an event", err)
		return
	}
	if old.Image != "" && old.Image != d.Image {
		a.removeImage(r, old.Image)
	}
	if old.ID == 0 {
		a.logger.InfoContext(r.Context(), "host created an event", "host", host.Name, "event", id)
	} else {
		a.logger.InfoContext(r.Context(), "host edited an event", "host", host.Name, "event", id)
		if f.Notify && !old.Cancelled() {
			a.notifyEdit(r, old, host)
		}
	}
	http.Redirect(w, r, "/events/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// notifyEdit tells the people coming to old what a host's edit changed.
func (a *App) notifyEdit(r *http.Request, old Event, host site.Host) {
	e, err := a.repo.Get(r.Context(), old.ID)
	if err == nil {
		var n int
		n, err = a.notifyChange(r.Context(), old, e, host)
		if n > 0 {
			a.logger.InfoContext(r.Context(), "told people of a change", "event", e.ID, "emails", n)
		}
	}
	if err != nil {
		a.logger.ErrorContext(r.Context(), "telling people of a change", "event", old.ID, "err", err)
	}
}

type cancelPage struct {
	Meta  meta
	Event card
	// Coming is how many people will be told.
	Coming int
}

// confirmCancel asks whether to cancel event {id}.
func (a *App) confirmCancel(w http.ResponseWriter, r *http.Request) {
	e, ok := a.eventFor(w, r)
	if !ok {
		return
	}
	if e.Cancelled() {
		http.Redirect(w, r, "/events/"+strconv.FormatInt(e.ID, 10), http.StatusSeeOther)
		return
	}
	coming, err := a.coming(r.Context(), e.ID)
	if err != nil {
		a.fail(w, r, "counting who's coming", err)
		return
	}
	a.render(w, r, http.StatusOK, "cancel", cancelPage{Meta: a.meta(r, "Cancel "+e.Name(), ""), Event: a.card(e.Public), Coming: len(coming)})
}

// cancel calls event {id} off. It stays on the site, marked cancelled.
func (a *App) cancel(w http.ResponseWriter, r *http.Request) {
	e, ok := a.eventFor(w, r)
	if !ok {
		return
	}
	if err := a.repo.Cancel(r.Context(), e.ID, a.now()); err != nil {
		a.fail(w, r, "cancelling an event", err)
		return
	}
	host, _ := a.deps.Hosts.Current(r)
	a.logger.InfoContext(r.Context(), "host cancelled an event", "host", host.Name, "event", e.ID)
	if !e.Cancelled() {
		e.Status = Cancelled
		n, err := a.notifyCancel(r.Context(), e, host)
		if err != nil {
			a.logger.ErrorContext(r.Context(), "telling people of a cancellation", "event", e.ID, "err", err)
		}
		a.logger.InfoContext(r.Context(), "told people of a cancellation", "event", e.ID, "emails", n)
	}
	http.Redirect(w, r, "/events/admin", http.StatusSeeOther)
}
