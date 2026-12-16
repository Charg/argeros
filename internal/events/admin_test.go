package events

import (
	"bytes"
	"context"
	"image"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// post sends a multipart form, as the editor does, with an optional image file.
func (ts *testSite) post(host, target string, fields map[string][]string, file []byte) response {
	ts.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, vs := range fields {
		for _, v := range vs {
			_ = mw.WriteField(k, v)
		}
	}
	if file != nil {
		fw, _ := mw.CreateFormFile("image", "IMG_0001.jpg")
		_, _ = fw.Write(file)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, origin+target, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return ts.do(host, req)
}

func (ts *testSite) count() int {
	ts.t.Helper()
	all, err := ts.repo.All(context.Background())
	if err != nil {
		ts.t.Fatal(err)
	}
	return len(all)
}

func eventFields(ts *testSite) map[string][]string {
	return map[string][]string{
		"title":           {"Bowling"},
		"blurb":           {"League night."},
		"start":           {"2026-12-17T19:15"},
		"end":             {"2026-12-17T21:00"},
		"venue_name":      {"Mission Bowling"},
		"venue_address":   {"Vesterbrogade 1"},
		"meeting_details": {secret},
		"capacity":        {"6"},
		"image_alt":       {"Grace mid-throw"},
		"hosts":           {strconv.FormatInt(ts.hosts.Chris, 10), strconv.FormatInt(ts.hosts.Grace, 10)},
		"action":          {"save"},
	}
}

func TestAdminIsForHosts(t *testing.T) {
	ts := newTestSite(t)
	id := ts.create(draft("Park", testNow.Add(24*time.Hour), ts.hosts.Chris))
	edit := "/events/admin/" + strconv.FormatInt(id, 10)

	for _, path := range []string{"/events/admin", "/events/admin/new", edit, edit + "/cancel"} {
		res := ts.get("", path)
		if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "/hosts/login?next=") {
			t.Errorf("GET %s without a host: %s %s", path, res.Status, res.Header.Get("Location"))
		}
	}
	for _, path := range []string{"/events/admin/new", edit, edit + "/cancel"} {
		if res := ts.post("", path, eventFields(ts), nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("POST %s without a host: %s", path, res.Status)
		}
	}
	// A host's browser tricked into posting from another site.
	req := httptest.NewRequest(http.MethodPost, origin+edit+"/cancel", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if res := ts.do("grace", req); res.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site POST: %s", res.Status)
	}
	if n := ts.count(); n != 1 {
		t.Errorf("%d events, want 1", n)
	}
	e, _ := ts.repo.GetPublic(context.Background(), id)
	if e.Cancelled() || e.Title != "Park" {
		t.Errorf("event changed without a host: %+v", e)
	}
	if strings.Contains(ts.get("", "/events/").body, "Edit") {
		t.Error("the public sees Edit links")
	}
}

func TestHostCreatesEditsAndCancels(t *testing.T) {
	ts := newTestSite(t)
	ctx := context.Background()

	res := ts.get("grace", "/events/admin")
	if res.StatusCode != http.StatusOK || !strings.Contains(res.body, "New event") {
		t.Fatalf("admin: %s\n%s", res.Status, res.body)
	}
	res = ts.get("grace", "/events/admin/new")
	if res.StatusCode != http.StatusOK || !strings.Contains(res.body, "Only sent to people you approve") {
		t.Fatalf("new event form: %s\n%s", res.Status, res.body)
	}
	// The host who is signed in is ticked; the other isn't.
	graceBox := `value="` + strconv.FormatInt(ts.hosts.Grace, 10) + `" checked`
	chrisBox := `value="` + strconv.FormatInt(ts.hosts.Chris, 10) + `" checked`
	if !strings.Contains(res.body, graceBox) || strings.Contains(res.body, chrisBox) {
		t.Errorf("host checkboxes:\n%s", res.body)
	}

	// Preview: nothing is saved.
	fields := eventFields(ts)
	fields["action"] = []string{"preview"}
	res = ts.post("grace", "/events/admin/new", fields, nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(res.body, "Preview") || !strings.Contains(res.body, "Thu 17 Dec, 7:15–9pm") {
		t.Errorf("preview: %s\n%s", res.Status, res.body)
	}
	if ts.count() != 0 {
		t.Fatal("a preview saved the event")
	}

	// Create, with a photo carrying GPS coordinates.
	res = ts.post("grace", "/events/admin/new", eventFields(ts), testJPEG(t, 2000, 1000, 0))
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("create: %s\n%s", res.Status, res.body)
	}
	all, _ := ts.repo.All(ctx)
	if len(all) != 1 {
		t.Fatalf("%d events", len(all))
	}
	id := all[0].ID
	if want := "/events/" + strconv.FormatInt(id, 10); res.Header.Get("Location") != want {
		t.Errorf("created, sent to %s, want %s", res.Header.Get("Location"), want)
	}
	e, err := ts.repo.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if e.Title != "Bowling" || e.MeetingDetails != secret || e.Capacity != 6 || len(e.Hosts) != 2 ||
		!e.Start.Equal(time.Date(2026, 12, 17, 18, 15, 0, 0, time.UTC)) || !e.End.Equal(time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)) {
		t.Errorf("created %+v", e)
	}
	if !imageName.MatchString(e.Image) {
		t.Fatalf("image %q", e.Image)
	}
	img := ts.get("", "/events/images/"+e.Image)
	if img.StatusCode != http.StatusOK || img.Header.Get("Content-Type") != "image/jpeg" || strings.Contains(img.body, "Exif") {
		t.Errorf("GET the image: %s %s", img.Status, img.Header.Get("Content-Type"))
	}
	if cfg, _, err := image.DecodeConfig(strings.NewReader(img.body)); err != nil || cfg.Width != MaxImageWidth {
		t.Errorf("served image: %+v, %v", cfg, err)
	}
	for _, bad := range []string{"..%2Fsite.db", "nope.jpg", strings.ToUpper(e.Image)} {
		if res := ts.get("", "/events/images/"+bad); res.StatusCode != http.StatusNotFound {
			t.Errorf("GET /events/images/%s: %s", bad, res.Status)
		}
	}

	// The host sees Edit links on the public pages; the public page still has no meeting details.
	page := ts.get("grace", "/events/"+strconv.FormatInt(id, 10))
	if !strings.Contains(page.body, `href="/events/admin/`+strconv.FormatInt(id, 10)+`"`) || strings.Contains(page.body, secret) {
		t.Errorf("event page to a host:\n%s", page.body)
	}
	if !strings.Contains(ts.get("chris", "/events/").body, ">Edit<") {
		t.Error("no Edit link on the events page for a host")
	}

	// Edit: the form holds the meeting details; change the title, drop Chris and the image.
	edit := "/events/admin/" + strconv.FormatInt(id, 10)
	form := ts.get("chris", edit)
	if form.StatusCode != http.StatusOK || !strings.Contains(form.body, secret) || !strings.Contains(form.body, `value="2026-12-17T19:15"`) {
		t.Fatalf("edit form: %s\n%s", form.Status, form.body)
	}
	fields = eventFields(ts)
	fields["title"] = []string{"Bowling, again"}
	fields["hosts"] = []string{strconv.FormatInt(ts.hosts.Grace, 10)}
	fields["current_image"] = []string{e.Image}
	fields["remove_image"] = []string{"1"}
	if res := ts.post("chris", edit, fields, nil); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("edit: %s\n%s", res.Status, res.body)
	}
	edited, _ := ts.repo.Get(ctx, id)
	if edited.Title != "Bowling, again" || len(edited.Hosts) != 1 || edited.Hosts[0].Name != "Grace" || edited.Image != "" {
		t.Errorf("edited %+v", edited)
	}
	if _, err := os.Stat(filepath.Join(ts.data, "events", "images", e.Image)); !os.IsNotExist(err) {
		t.Errorf("the removed image is still stored: %v", err)
	}

	// Cancel, after a confirmation step.
	confirm := ts.get("chris", edit+"/cancel")
	if confirm.StatusCode != http.StatusOK || !strings.Contains(confirm.body, "Yes, cancel it") {
		t.Fatalf("confirm: %s\n%s", confirm.Status, confirm.body)
	}
	if res := ts.post("chris", edit+"/cancel", nil, nil); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("cancel: %s", res.Status)
	}
	if e, _ := ts.repo.Get(ctx, id); !e.Cancelled() {
		t.Error("not cancelled")
	}
	if !strings.Contains(ts.get("", "/events/"+strconv.FormatInt(id, 10)).body, "This event is cancelled.") {
		t.Error("no cancelled banner")
	}
	if !strings.Contains(ts.get("", "/events/").body, `class="hero cancelled"`) {
		t.Error("the cancelled event isn't listed as cancelled")
	}
	if !strings.Contains(ts.get("chris", "/events/admin").body, "Cancelled") {
		t.Error("the admin page doesn't show the event as cancelled")
	}
}

func TestEditorEmoji(t *testing.T) {
	ts := newTestSite(t)
	ctx := context.Background()
	save := func(pick, typed string) Event {
		t.Helper()
		fields := eventFields(ts)
		fields["emoji_pick"] = []string{pick}
		fields["emoji"] = []string{typed}
		res := ts.post("grace", "/events/admin/new", fields, nil)
		if res.StatusCode != http.StatusSeeOther {
			t.Fatalf("pick %q, typed %q: %s\n%s", pick, typed, res.Status, res.body)
		}
		all, _ := ts.repo.All(ctx)
		e, _ := ts.repo.Get(ctx, all[0].ID) // the latest
		return e
	}
	if e := save("🍜", ""); e.Emoji != "🍜" {
		t.Errorf("a quick pick saved %q", e.Emoji)
	}
	if e := save("🍜", " 👩‍🍳 "); e.Emoji != "👩‍🍳" {
		t.Errorf("a typed emoji over a pick saved %q", e.Emoji)
	}
	e := save("", "")
	if e.Emoji != "" {
		t.Errorf("none saved %q", e.Emoji)
	}

	// The edit form shows the current emoji chosen: a quick pick, or another in the field.
	id := save("🏖️", "").ID
	form := ts.get("grace", "/events/admin/"+strconv.FormatInt(id, 10))
	if !strings.Contains(form.body, `value="🏖️" checked`) || !strings.Contains(form.body, `id="emoji" name="emoji" value=""`) {
		t.Errorf("edit form with a quick pick:\n%s", form.body)
	}
	form = ts.get("grace", "/events/admin/"+strconv.FormatInt(e.ID, 10))
	if !strings.Contains(form.body, `value="" checked`) {
		t.Errorf("edit form with no emoji:\n%s", form.body)
	}

	// A preview keeps the emoji, and shows it.
	fields := eventFields(ts)
	fields["action"] = []string{"preview"}
	fields["emoji"] = []string{"🦦"}
	res := ts.post("grace", "/events/admin/new", fields, nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(res.body, `name="emoji" value="🦦"`) {
		t.Errorf("preview: %s\n%s", res.Status, res.body)
	}

	// More than one emoji is refused, under the field, and what was typed is kept.
	fields = eventFields(ts)
	fields["emoji"] = []string{"🎳🎳"}
	res = ts.post("grace", "/events/admin/new", fields, nil)
	if res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(res.body, `id="emoji-error">Just one emoji, or none.`) ||
		!strings.Contains(res.body, `value="🎳🎳"`) {
		t.Errorf("two emoji: %s\n%s", res.Status, res.body)
	}
	if n := ts.count(); n != 4 {
		t.Errorf("%d events, want 4", n)
	}
}

func TestEditorRefuses(t *testing.T) {
	ts := newTestSite(t)
	cases := map[string]struct {
		change func(map[string][]string)
		file   []byte
		want   string
	}{
		"not an image": {file: []byte("#!/bin/sh\necho pwned\n"), want: "isn&#39;t a JPEG, PNG or WebP image"},
		"no hosts":     {change: func(f map[string][]string) { delete(f, "hosts") }, want: "Someone has to host it."},
		"unknown host": {change: func(f map[string][]string) { f["hosts"] = []string{"999"} }, want: "Someone has to host it."},
		"no title":     {change: func(f map[string][]string) { f["title"] = []string{" "} }, want: "Give it a title."},
		"bad start":    {change: func(f map[string][]string) { f["start"] = []string{"tomorrow"} }, want: "That isn&#39;t a date and time."},
		"bad capacity": {change: func(f map[string][]string) { f["capacity"] = []string{"lots"} }, want: "A number of people"},
		"end first":    {change: func(f map[string][]string) { f["end"] = []string{"2026-12-17T18:00"} }, want: "It has to end after it starts."},
	}
	for name, c := range cases {
		fields := eventFields(ts)
		if c.change != nil {
			c.change(fields)
		}
		res := ts.post("grace", "/events/admin/new", fields, c.file)
		if res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(res.body, c.want) {
			t.Errorf("%s: %s, want %q in:\n%s", name, res.Status, c.want, res.body)
		}
		// What was typed is kept.
		if c.change == nil && !strings.Contains(res.body, secret) {
			t.Errorf("%s: the form lost what was typed", name)
		}
	}
	if n := ts.count(); n != 0 {
		t.Errorf("%d events saved", n)
	}
	if entries, _ := os.ReadDir(filepath.Join(ts.data, "events", "images")); len(entries) != 0 {
		t.Errorf("%d images stored", len(entries))
	}
	if res := ts.get("grace", "/events/admin/999"); res.StatusCode != http.StatusNotFound {
		t.Errorf("editing a missing event: %s", res.Status)
	}
}

// trickle is an upload from a slow connection: it hands over its data a chunk at a time.
type trickle struct {
	data  []byte
	chunk int
	every time.Duration
}

func (tr *trickle) Read(p []byte) (int, error) {
	if len(tr.data) == 0 {
		return 0, io.EOF
	}
	time.Sleep(tr.every)
	n := copy(p[:min(len(p), tr.chunk)], tr.data)
	tr.data = tr.data[n:]
	return n, nil
}

// A host on a slow connection uploads an image that takes longer than the server's ReadTimeout,
// which is right for every other request but not for the editor's.
func TestSlowUploadOutlastsReadTimeout(t *testing.T) {
	ts := newTestSite(t)
	srv := httptest.NewUnstartedServer(ts.handler)
	srv.Config.ReadTimeout = 200 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, vs := range eventFields(ts) {
		for _, v := range vs {
			_ = mw.WriteField(k, v)
		}
	}
	fw, _ := mw.CreateFormFile("image", "IMG_0001.jpg")
	_, _ = fw.Write(testJPEG(t, 400, 200, 0))
	_ = mw.Close()
	// About 600ms in all, three times the ReadTimeout.
	chunk := body.Len()/12 + 1
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/events/admin/new",
		&trickle{data: body.Bytes(), chunk: chunk, every: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = int64(body.Len())
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(&http.Cookie{Name: "test_host", Value: "grace"})
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("slow upload: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusSeeOther {
		got, _ := io.ReadAll(res.Body)
		t.Fatalf("slow upload: %s\n%s", res.Status, got)
	}
	if n := ts.count(); n != 1 {
		t.Errorf("%d events saved, want 1", n)
	}
}

// slowUpload posts the editor's form with an image as grace, trickled over about 600ms, to a
// server with the given timeouts, and returns the response or the client's error.
func slowUpload(t *testing.T, ts *testSite, readTimeout, writeTimeout time.Duration) (*http.Response, error) {
	t.Helper()
	srv := httptest.NewUnstartedServer(ts.handler)
	srv.Config.ReadTimeout = readTimeout
	srv.Config.WriteTimeout = writeTimeout
	srv.Start()
	t.Cleanup(srv.Close)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, vs := range eventFields(ts) {
		for _, v := range vs {
			_ = mw.WriteField(k, v)
		}
	}
	fw, _ := mw.CreateFormFile("image", "IMG_0001.jpg")
	_, _ = fw.Write(testJPEG(t, 400, 200, 0))
	_ = mw.Close()
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/events/admin/new",
		&trickle{data: body.Bytes(), chunk: body.Len()/12 + 1, every: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = int64(body.Len())
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(&http.Cookie{Name: "test_host", Value: "grace"})
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err == nil {
		t.Cleanup(func() { _ = res.Body.Close() })
	}
	return res, err
}

// setUploadAllowance sets uploadReadTimeout for one test.
func setUploadAllowance(t *testing.T, d time.Duration) {
	old := uploadReadTimeout
	uploadReadTimeout = d
	t.Cleanup(func() { uploadReadTimeout = old })
}

// The server's WriteTimeout runs while the body uploads too: a slow upload within the editor's
// allowance still gets its answer, not a dropped connection after the event is saved.
func TestSlowUploadOutlastsWriteTimeout(t *testing.T) {
	setUploadAllowance(t, 2*time.Second)
	ts := newTestSite(t)
	res, err := slowUpload(t, ts, 200*time.Millisecond, 400*time.Millisecond)
	if err != nil {
		t.Fatalf("slow upload: %v (%d events saved)", err, ts.count())
	}
	if res.StatusCode != http.StatusSeeOther {
		got, _ := io.ReadAll(res.Body)
		t.Fatalf("slow upload: %s\n%s", res.Status, got)
	}
	if n := ts.count(); n != 1 {
		t.Errorf("%d events saved, want 1", n)
	}
}

// The editor's allowance is a limit too: an upload slower than it is refused and nothing is saved.
func TestSlowUploadOverAllowance(t *testing.T) {
	setUploadAllowance(t, 300*time.Millisecond)
	ts := newTestSite(t)
	res, err := slowUpload(t, ts, 200*time.Millisecond, 400*time.Millisecond)
	if err == nil && res.StatusCode == http.StatusSeeOther {
		t.Errorf("an upload slower than the allowance was saved: %s", res.Status)
	}
	if n := ts.count(); n != 0 {
		t.Errorf("%d events saved, want 0", n)
	}
}
